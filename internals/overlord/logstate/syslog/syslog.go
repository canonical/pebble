package syslog

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"runtime/trace"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/canonical/pebble/internals/servicelog"
)

const (
	maxRequestEntries          = 100
	dialTimeout                = 10 * time.Second
	canonicalPrivEnterpriseNum = 28978
	initialSendBufferSize      = 4 * 1024
	priorityAndVersionPrefix   = "<13>1 " // priority 13 = 1*8+5 (facility user, priority notice), version 1
	maxUDPMessageSize          = 4000     // Maximum size of a UDP syslog message payload
)

type ClientOptions struct {
	MaxRequestEntries int
	Location          string
	Hostname          string
	SDID              string
	DialTimeout       time.Duration
}

type Client struct {
	options *ClientOptions

	// To store log entries, keep a buffer of size 2*MaxRequestEntries with a
	// sliding window "entries" of size MaxRequestEntries.
	buffer  []servicelog.Entry
	entries []servicelog.Entry

	// Store the custom labels (syslog's structured-data) for each service
	labels map[string]string

	// connection info
	conn     net.Conn
	location *url.URL
	closed   bool

	sendBuf bytes.Buffer
}

func fillDefaultOptions(options *ClientOptions) {
	if options.MaxRequestEntries == 0 {
		options.MaxRequestEntries = maxRequestEntries
	}
	if options.DialTimeout == 0 {
		options.DialTimeout = dialTimeout
	}
}

// NewClient creates a syslog client.
func NewClient(options *ClientOptions) (*Client, error) {
	opts := *options
	fillDefaultOptions(&opts)

	u, err := url.Parse(opts.Location)
	if err != nil {
		return nil, fmt.Errorf("invalid syslog server location: %v", err)
	}
	if (u.Scheme != "tcp" && u.Scheme != "udp") || u.Host == "" {
		return nil, fmt.Errorf(`invalid syslog server location %q, must be in form "tcp://host:port" or "udp://host:port"`, opts.Location)
	}

	c := &Client{
		location: u,
		options:  &opts,
		buffer:   make([]servicelog.Entry, 2*opts.MaxRequestEntries),
		labels:   make(map[string]string),
	}
	c.entries = c.buffer[:0]
	c.sendBuf.Grow(initialSendBufferSize)

	return c, nil
}

// SetLabels formats the given service's labels into a structured-data section
// for a syslog message, according to RFC5424 section 6
func (c *Client) SetLabels(serviceName string, labels map[string]string) {
	if labels == nil {
		delete(c.labels, serviceName)
		return
	}
	var buf strings.Builder

	sdID := c.options.SDID
	if sdID == "" {
		sdID = "pebble"
	}
	fmt.Fprintf(&buf, "[%s@%d", sdID, canonicalPrivEnterpriseNum)

	// Sort label keys to get deterministic output
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		fmt.Fprintf(&buf, " %s=\"", key)
		value := labels[key]
		// escape the value according to RFC5424 6.3.3
		for i := range value {
			// don't use "for _, c := range value" as we don't want runes
			c := value[i]
			if c == '"' || c == '\\' || c == ']' {
				buf.WriteByte('\\')
			}
			buf.WriteByte(c)
		}
		buf.WriteByte('"')
	}
	buf.WriteByte(']')
	c.labels[serviceName] = buf.String()
}

func (c *Client) Add(entry servicelog.Entry) error {
	if len(c.entries) >= c.options.MaxRequestEntries {
		// 'entries' is full - remove the first element to make room
		// Zero the removed element to allow garbage collection
		c.entries[0] = servicelog.Entry{}
		c.entries = c.entries[1:]
	}

	if len(c.entries) >= cap(c.entries) {
		// Copy all the elements to the start of the buffer
		copy(c.buffer, c.entries)

		// Reset the view into the buffer
		c.entries = c.buffer[:len(c.entries):len(c.buffer)]

		// Zero removed elements to allow garbage collection
		for i := len(c.entries); i < len(c.buffer); i++ {
			c.buffer[i] = servicelog.Entry{}
		}
	}

	entry.Message = strings.TrimSuffix(entry.Message, "\n")

	c.entries = append(c.entries, entry)
	return nil
}

func (c *Client) ensureConnected(ctx context.Context) error {
	region := trace.StartRegion(ctx, "Client.ensureConnected")
	defer region.End()
	if c.conn != nil {
		return nil
	} else if c.closed {
		return fmt.Errorf("write to closed SyslogBackend")
	}

	d := net.Dialer{Timeout: c.options.DialTimeout}
	conn, err := d.DialContext(ctx, c.location.Scheme, c.location.Host)
	if err != nil {
		return fmt.Errorf("cannot connect to %s: %w", c.location, err)
	}

	c.conn = conn
	return nil
}

func (c *Client) Close() error {
	c.closed = true
	if c.conn == nil {
		return nil
	}

	err := c.conn.Close()
	c.conn = nil
	return err
}

// encodeOneEntry encodes common parts for UDP and TCP syslog entries into c.sendBuf
func (c *Client) encodeOneEntry(entry *servicelog.Entry, messageSuffix string, timeBuf []byte) {
	hostname := c.options.Hostname
	if hostname == "" {
		hostname = "-"
	}

	structuredData, ok := c.labels[entry.Service]
	if !ok {
		structuredData = "-"
	}

	// Message format as per RFC 5424: <PRI>VERSION TIMESTAMP HOSTNAME APP-NAME PROCID MSGID STRUCTURED-DATA MSG
	c.sendBuf.WriteString(priorityAndVersionPrefix)
	c.sendBuf.Write(timeBuf)
	c.sendBuf.WriteByte(' ')
	c.sendBuf.WriteString(hostname)
	c.sendBuf.WriteByte(' ')
	c.sendBuf.WriteString(entry.Service)
	c.sendBuf.WriteString(" - - ")
	c.sendBuf.WriteString(structuredData)
	c.sendBuf.WriteByte(' ')
	c.sendBuf.WriteString(entry.Message)
	if messageSuffix != "" {
		c.sendBuf.WriteString(messageSuffix)
	}
}

func (c *Client) buildSendBufferTCP() {
	c.sendBuf.Reset()
	hostname := c.options.Hostname
	if hostname == "" {
		hostname = "-"
	}

	// Reuse timeBuf and lengthBuf across all entries to avoid allocations
	timeBuf := make([]byte, 0, len("2006-01-02T15:04:05.123456789Z"))
	lengthBuf := make([]byte, 0, 8)

	for _, entry := range c.entries {
		structuredData, ok := c.labels[entry.Service]
		if !ok {
			structuredData = "-"
		}

		timeBuf = entry.Time.AppendFormat(timeBuf[:0], time.RFC3339Nano)

		// TCP: Octet framing as per RFC 5425: <length> <message>
		frameLength := len(priorityAndVersionPrefix) + len(timeBuf) + 1 + len(hostname) + 1 +
			len(entry.Service) + 5 + len(structuredData) + 1 + len(entry.Message)
		lengthBuf = strconv.AppendInt(lengthBuf[:0], int64(frameLength), 10)
		c.sendBuf.Write(lengthBuf)
		c.sendBuf.WriteByte(' ')
		c.encodeOneEntry(&entry, "", timeBuf)
	}
}

// Flush sends buffered logs to the syslog endpoint.
func (c *Client) Flush(ctx context.Context) error {
	region := trace.StartRegion(ctx, "Client.Flush")
	defer region.End()
	if len(c.entries) == 0 {
		return nil
	}

	if c.location.Scheme == "udp" {
		return c.flushUDP(ctx)
	}
	return c.flushTCP(ctx)
}

func (c *Client) flushTCP(ctx context.Context) error {
	region := trace.StartRegion(ctx, "Client.flushTCP")
	defer region.End()
	err := c.ensureConnected(ctx)
	if err != nil {
		return err
	}

	c.buildSendBufferTCP()
	_, err = io.Copy(c.conn, &c.sendBuf)
	if err != nil {
		// The connection might be bad. Close and reset it for later reconnection attempt(s).
		c.conn.Close()
		c.conn = nil
		return fmt.Errorf("cannot send syslogs: %w", err)
	}

	c.resetBuffer()
	return nil
}

func (c *Client) flushUDP(ctx context.Context) error {
	region := trace.StartRegion(ctx, "Client.flushUDP")
	defer region.End()
	// For UDP, we send each message as a separate datagram (RFC 5426 section 3.1)
	// UDP connections don't need persistent state, so we create a fresh connection

	// Reuse timeBuf across all entries to avoid allocations
	timeBuf := make([]byte, 0, len("2006-01-02T15:04:05.123456789Z"))

	for i, entry := range c.entries {
		c.sendBuf.Reset()
		err := c.ensureConnected(ctx)
		if err != nil {
			return err
		}

		messageSuffix := ""
		if len(entry.Message) > maxUDPMessageSize {
			messageSuffix = "..."
			entry.Message = entry.Message[:maxUDPMessageSize-len(messageSuffix)]
		}

		timeBuf = entry.Time.AppendFormat(timeBuf[:0], time.RFC3339Nano)
		c.encodeOneEntry(&entry, messageSuffix, timeBuf)

		_, err = io.Copy(c.conn, &c.sendBuf)
		if err != nil {
			// Error occurred, close and reset connection so we reconnect next time around.
			// Has sent i entries successfully, remove them from the buffer.
			c.resetBufferToIndex(i)
			c.conn.Close()
			c.conn = nil
			return fmt.Errorf("cannot send syslogs: %w", err)
		}
	}

	// resetBuffer has the same effect as resetBufferToIndex(len(c.entries)),
	// but is more efficient, since it avoids future possible entry copying in `Add`.
	c.resetBuffer()
	return nil
}

func (c *Client) resetBufferToIndex(last int) {
	for i := range last {
		c.entries[i] = servicelog.Entry{}
	}
	c.entries = c.entries[last:]
}

func (c *Client) resetBuffer() {
	for i := range c.entries {
		c.entries[i] = servicelog.Entry{}
	}
	c.entries = c.buffer[:0]
}
