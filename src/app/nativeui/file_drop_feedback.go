package nativeui

// FileDropInterest is the destination's read-only file drop capability.
// A claiming but unavailable widget blocks a drop rather than passing the
// operation through to an unrelated parent (for example the Editor behind
// a disconnected remote file pane).
type FileDropInterest interface {
	FileDropInterest() (claims, available bool)
}

func (u *UI) filesAt(p Point) (Widget, Rect) {
	target := u.hit(p)
	if target == nil {
		return nil, Rect{}
	}
	root := u.Root
	for i := len(u.overlays) - 1; i >= 0; i-- {
		if contains(u.overlays[i].Widget, target) {
			root = u.overlays[i].Widget
			break
		}
	}
	var accepting Widget
	var area Rect
	for w := target; w != nil; w = Parent(root, w) {
		if w.Base().Disabled {
			return nil, Rect{}
		}
		if accepting == nil {
			if interest, ok := w.(FileDropInterest); ok {
				if claims, available := interest.FileDropInterest(); claims {
					if !available {
						return nil, Rect{}
					}
					accepting, area = w, w.Base().Bounds
				}
			}
		} else {
			area = area.Intersect(w.Base().Bounds)
		}
	}
	return accepting, area
}

// PreviewFileDrop tests only the visible target, never inspecting the source.
func (u *UI) PreviewFileDrop(p Point) bool {
	old, oldPos := u.fileDrag, u.fileDragAt
	u.fileDragAt = p
	w, _ := u.filesAt(p)
	u.fileDrag = w != nil
	if old != u.fileDrag || u.fileDrag && oldPos != p {
		u.Ctx.Invalidate()
	}
	return u.fileDrag
}

// FileDropTarget reports the current preview widget, if still eligible.
func (u *UI) FileDropTarget() Widget {
	if !u.fileDrag {
		return nil
	}
	w, _ := u.filesAt(u.fileDragAt)
	return w
}

func (u *UI) ClearFileDropPreview() {
	if u.fileDrag {
		u.fileDrag = false
		u.Ctx.Invalidate()
	}
}

// CommitFileDrop repeats hit-testing after Windows supplies the real selection.
// Existing receiver events retain all destination/format/auth/overwrite checks.
func (u *UI) CommitFileDrop(p Point, files []string) bool {
	u.ClearFileDropPreview()
	w, _ := u.filesAt(p)
	if w == nil || len(files) == 0 {
		return false
	}
	ok := u.bubble(u.hit(p), &Event{Kind: FileDrop, Pos: p, Files: files})
	if ok {
		u.Ctx.Invalidate()
	}
	return ok
}

func (u *UI) paintFileDrop(c Canvas, win Rect) {
	if !u.fileDrag {
		return
	}
	w, r := u.filesAt(u.fileDragAt)
	if w == nil {
		return
	}
	r = r.Intersect(win)
	if r.Empty() {
		return
	}
	c.PushClip(r)
	defer c.PopClip()
	tint := u.Ctx.Theme.AccentBg
	tint.A = 56
	c.FillRect(r, tint)
	const dash, gap, weight = 6, 4, 2
	for x := r.X + 1; x < r.Right()-1; x += dash + gap {
		end := min(x+dash, r.Right()-1)
		c.Line(Point{x, r.Y + 1}, Point{end, r.Y + 1}, weight, u.Ctx.Theme.Accent)
		c.Line(Point{x, r.Bottom() - 1}, Point{end, r.Bottom() - 1}, weight, u.Ctx.Theme.Accent)
	}
	for y := r.Y + 1; y < r.Bottom()-1; y += dash + gap {
		end := min(y+dash, r.Bottom()-1)
		c.Line(Point{r.X + 1, y}, Point{r.X + 1, end}, weight, u.Ctx.Theme.Accent)
		c.Line(Point{r.Right() - 1, y}, Point{r.Right() - 1, end}, weight, u.Ctx.Theme.Accent)
	}
}
