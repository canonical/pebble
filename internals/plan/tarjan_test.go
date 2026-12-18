// This file was copied from mgo, MongoDB driver for Go.
//
// Copyright (c) 2010-2013 - Gustavo Niemeyer <gustavo@niemeyer.net>
//
// All rights reserved.
//
// Redistribution and use in source and binary forms, with or without
// modification, are permitted provided that the following conditions are met:
//
// 1. Redistributions of source code must retain the above copyright notice, this
//    list of conditions and the following disclaimer.
// 2. Redistributions in binary form must reproduce the above copyright notice,
//    this list of conditions and the following disclaimer in the documentation
//    and/or other materials provided with the distribution.
//
// THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND
// ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED
// WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
// DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER OR CONTRIBUTORS BE LIABLE FOR
// ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES
// (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES;
// LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND
// ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
// (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS
// SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

package plan

import (
	. "gopkg.in/check.v1"
)

type TarjanSuite struct{}

var _ = Suite(TarjanSuite{})

func (TarjanSuite) TestExample(c *C) {
	successors := map[string][]string{
		"1": {"2", "3"},
		"2": {"1", "5"},
		"3": {"4"},
		"4": {"3", "5"},
		"5": {"6"},
		"6": {"7"},
		"7": {"8"},
		"8": {"6", "9"},
		"9": {},
	}

	c.Assert(tarjanSort(successors), DeepEquals, [][][]string{
		{
			{"9"},
			{"6", "7", "8"},
			{"5"},
			{"3", "4"},
			{"1", "2"},
		},
	})
}

func (TarjanSuite) TestGraphShapes(c *C) {
	tests := []struct {
		name       string
		successors map[string][]string
		expected   [][][]string
	}{
		{
			name: "empty graph",
		},
		{
			name: "single node",
			successors: map[string][]string{
				"a": {},
			},
			expected: [][][]string{
				{{"a"}},
			},
		},
		{
			name: "chain",
			successors: map[string][]string{
				"a": {"b"},
				"b": {"c"},
				"c": {},
			},
			expected: [][][]string{
				{
					{"c"},
					{"b"},
					{"a"},
				},
			},
		},
		{
			name: "cycle",
			successors: map[string][]string{
				"a": {"b"},
				"b": {"c"},
				"c": {"a"},
			},
			expected: [][][]string{
				{
					{"a", "b", "c"},
				},
			},
		},
		{
			name: "cycle with dependencies",
			successors: map[string][]string{
				"a": {"b"},
				"b": {"a", "c"},
				"c": {"d"},
				"d": {},
			},
			expected: [][][]string{
				{
					{"d"},
					{"c"},
					{"a", "b"},
				},
			},
		},
		{
			name: "converging branches are one graph",
			successors: map[string][]string{
				"a": {"c"},
				"b": {"c"},
				"c": {},
			},
			expected: [][][]string{
				{
					{"c"},
					{"a"},
					{"b"},
				},
			},
		},
		{
			name: "successor-only nodes are included",
			successors: map[string][]string{
				"a": {"b"},
			},
			expected: [][][]string{
				{
					{"b"},
					{"a"},
				},
			},
		},
		{
			name: "self and duplicate edges",
			successors: map[string][]string{
				"a": {"a", "b", "b"},
				"b": {},
			},
			expected: [][][]string{
				{
					{"b"},
					{"a"},
				},
			},
		},
		{
			name: "disconnected graphs and isolated nodes",
			successors: map[string][]string{
				"a": {},
				"b": {"c"},
				"d": {"e"},
				"e": {"d"},
			},
			expected: [][][]string{
				{
					{"a"},
				},
				{
					{"c"},
					{"b"},
				},
				{
					{"d", "e"},
				},
			},
		},
		{
			name: "graphs ordered by smallest node",
			successors: map[string][]string{
				"z": {"a"},
				"b": {"c"},
			},
			expected: [][][]string{
				{
					{"a"},
					{"z"},
				},
				{
					{"c"},
					{"b"},
				},
			},
		},
	}

	for _, test := range tests {
		c.Check(tarjanSort(test.successors), DeepEquals, test.expected,
			Commentf("test case %q", test.name))
	}
}

func (TarjanSuite) TestDeterministic(c *C) {
	successors := map[string][]string{
		"a": {"b", "c"},
		"b": {"a"},
		"c": {"d"},
		"d": {"c"},
		"e": {},
		"f": {"g"},
	}

	expected := tarjanSort(successors)
	for range 100 {
		c.Assert(tarjanSort(successors), DeepEquals, expected)
	}
}
