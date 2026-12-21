package nativeuitest

// Go 1.20 compatibility: this app builds with Go 1.20.14 so it keeps
// running on Windows Server 2012 (AGENTS.md). Go 1.21 added min and max
// as builtins; these package-level versions behave the same way.

type ordered interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64 | ~string
}

func min[T ordered](a T, rest ...T) T {
	for _, v := range rest {
		if v < a {
			a = v
		}
	}
	return a
}

func max[T ordered](a T, rest ...T) T {
	for _, v := range rest {
		if v > a {
			a = v
		}
	}
	return a
}
