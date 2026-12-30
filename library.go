package main

import (
	"path"
	"slices"
	"sort"
	"strings"
)

type Request struct {
	IDs     []int
	Token   string
	Approve []string
	Options
	Key, Filter, Year, Folder, Search, Sort, Hash string
	Auto                                          bool
	Offset, Revision, Index                       int
}
type Row struct {
	Index                          int
	Name, Folder, Date, Type, Hash string
	Size                           int64
}
type Results struct {
	Matches        []int
	Rows           []Row
	Years, Folders []string
	Counts         map[string]int
	Total          int
	Bytes          int64
	Revision       int
}

func query(items []Entry, q Request, rev int) Results {
	res := Results{Counts: map[string]int{}, Revision: rev}
	years, dirs := map[string]bool{}, map[string]bool{}
	indexes := make([]int, 0, len(items))
	search := strings.ToLower(strings.TrimSpace(q.Search))
	for i, x := range items {
		yr := x.Date
		if len(yr) == 10 {
			yr = yr[:4]
		}
		dir := path.Dir(x.Original)
		dirs[dir] = true
		years[yr] = true
		res.Counts["All files"]++
		res.Counts[x.Type]++
		res.Counts[x.Group]++
		res.Bytes += x.Size
		if q.Filter != "" && q.Filter != "All files" && q.Filter != x.Type && q.Filter != x.Group {
			continue
		}
		if q.Year != "" && q.Year != yr || q.Folder != "" && q.Folder != dir {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(x.Original+" "+x.Date), search) {
			continue
		}
		indexes = append(indexes, i)
	}
	for y := range years {
		res.Years = append(res.Years, y)
	}
	for d := range dirs {
		res.Folders = append(res.Folders, d)
	}
	sort.Strings(res.Years)
	slices.Reverse(res.Years)
	sort.Strings(res.Folders)
	switch q.Sort {
	case "old":
		slices.Reverse(indexes)
	case "size":
		sort.SliceStable(indexes, func(i, j int) bool { return items[indexes[i]].Size > items[indexes[j]].Size })
	case "name":
		sort.SliceStable(indexes, func(i, j int) bool {
			return path.Base(items[indexes[i]].Original) < path.Base(items[indexes[j]].Original)
		})
	}
	res.Matches = indexes
	res.Total = len(indexes)
	start := max(0, min(q.Offset, len(indexes)))
	for _, i := range indexes[start:min(len(indexes), start+80)] {
		x := items[i]
		res.Rows = append(res.Rows, Row{i, path.Base(x.Original), path.Dir(x.Original), x.Date, x.Type, x.Hash, x.Size})
	}
	return res
}
