package main

const vsNamedBig = 64 << 20

// vsNamedSplit takes the files that come from a shadow copy anyway off the
// plan, and the large ones, of which only the changed blocks are sent.
func vsNamedSplit(files []vsChange, held []string, size func(string) int64) (small, big []vsChange) {
	for _, c := range files {
		switch {
		case containsFold(held, c.Path):
		case vsDataOnly(c.Reason) && size(c.Path) >= vsNamedBig:
			big = append(big, c)
		default:
			small = append(small, c)
		}
	}
	return small, big
}
