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
	"sort"
)

// tarjanSort returns the strongly connected components, sorted by successors and
// additionally sorted into disjoint-sets.
func tarjanSort(successors map[string][]string) [][][]string {
	// This uses Tarjan's SCC algorithm:
	// - http://en.wikipedia.org/wiki/Tarjan%27s_strongly_connected_components_algorithm
	// In addition it uses Tarjan and van Leeuwen's path splitting algorithm for sorting
	// SCCs into disjoint-sets.
	// - https://en.wikipedia.org/wiki/Disjoint-set_data_structure#Finding_set_representatives
	data := &tarjanData{
		successors: successors,
		nodes:      make([]tarjanNode, 0, len(successors)),
		index:      make(map[string]int, len(successors)),
		weak:       make(map[string]string, len(successors)),
	}

	// Stabilize iteration through successors map to prevent
	// disjointed components producing unstable output due to
	// golang map randomized iteration.
	stableIDs := make([]string, 0, len(successors))
	for id := range successors {
		stableIDs = append(stableIDs, id)
	}
	sort.Strings(stableIDs)
	for _, id := range stableIDs {
		if _, seen := data.index[id]; !seen {
			data.strongConnect(id)
		}
	}

	// Sort nodes within each strongly connected component to stabilize the output.
	for _, ids := range data.output {
		sort.Sort(idList(ids))
	}

	return data.graphs()
}

type tarjanData struct {
	successors map[string][]string
	output     [][]string

	nodes []tarjanNode
	stack []string
	index map[string]int
	weak  map[string]string
}

type tarjanNode struct {
	lowlink int
	stacked bool
}

type idList []string

// weakFind returns the representative of id's weakly connected component
// using Tarjan and van Leeuwen's disjoint-set path splitting algorithm.
func (data *tarjanData) weakFind(x string) string {
	for {
		parent, ok := data.weak[x]
		if !ok {
			data.weak[x] = x
			return x
		} else if parent == x {
			return x
		}
		x, data.weak[x] = parent, data.weak[parent]
	}
}

// weakUnion joins the weakly connected components containing a and b.
func (data *tarjanData) weakUnion(a, b string) {
	a = data.weakFind(a)
	b = data.weakFind(b)
	if a != b {
		data.weak[b] = a
	}
}

// graphs groups the strongly connected components by weak connectivity,
// retaining the dependency order of the SCCs within each graph.
func (data *tarjanData) graphs() [][][]string {
	graphIndexes := make(map[string]int)
	var graphs [][][]string
	for _, scc := range data.output {
		root := data.weakFind(scc[0])
		graphIndex, ok := graphIndexes[root]
		if !ok {
			graphIndex = len(graphs)
			graphIndexes[root] = graphIndex
			graphs = append(graphs, nil)
		}
		graphs[graphIndex] = append(graphs[graphIndex], scc)
	}

	// The order of independent graphs is not significant, but stabilize it.
	sort.Slice(graphs, func(i, j int) bool {
		return firstGraphID(graphs[i]) < firstGraphID(graphs[j])
	})
	return graphs
}

// firstGraphID returns the first node ID in a graph whose SCCs have sorted IDs.
func firstGraphID(graph [][]string) string {
	first := graph[0][0]
	for _, scc := range graph[1:] {
		if scc[0] < first {
			first = scc[0]
		}
	}
	return first
}

func (l idList) Len() int           { return len(l) }
func (l idList) Swap(i, j int)      { l[i], l[j] = l[j], l[i] }
func (l idList) Less(i, j int) bool { return l[i] < l[j] }

func (data *tarjanData) strongConnect(id string) *tarjanNode {
	index := len(data.nodes)
	data.index[id] = index
	data.stack = append(data.stack, id)
	data.nodes = append(data.nodes, tarjanNode{index, true})
	data.weakFind(id)
	node := &data.nodes[index]

	for _, succid := range data.successors[id] {
		// Every edge joins its endpoints in the same weak component, even
		// when it does not make them part of the same SCC.
		data.weakUnion(id, succid)

		succindex, seen := data.index[succid]
		if !seen {
			succnode := data.strongConnect(succid)
			if succnode.lowlink < node.lowlink {
				node.lowlink = succnode.lowlink
			}
		} else if data.nodes[succindex].stacked {
			// Part of the current strongly-connected component.
			if succindex < node.lowlink {
				node.lowlink = succindex
			}
		}
	}

	if node.lowlink == index {
		// Root node; pop stack and output new
		// strongly-connected component.
		var scc []string
		i := len(data.stack) - 1
		for {
			stackid := data.stack[i]
			stackindex := data.index[stackid]
			data.nodes[stackindex].stacked = false
			scc = append(scc, stackid)
			if stackindex == index {
				break
			}
			i--
		}
		data.stack = data.stack[:i]
		data.output = append(data.output, scc)
	}

	return node
}
