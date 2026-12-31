package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/aarzilli/yacco/buf"
	"github.com/aarzilli/yacco/config"
	"github.com/aarzilli/yacco/hl"
	"github.com/aarzilli/yacco/util"
)

func editOpen(path string, create bool) (*Editor, error) {
	//println("editOpen call:", path)
	dir := filepath.Dir(path)
	name := filepath.Base(path)

	b, err := buf.NewBuffer(dir, name, create, Wnd.Prop["indentchar"], hl.New(config.LanguageRules, name))
	if err != nil {
		return nil, err
	}
	watchBuffer(b)
	return NewEditor(b), nil
}

// watchBuffer starts watching the file associated with b for changes.
// The parent directory is watched, instead of the file, because a watch on
// a file is lost when the file is replaced (which is how many programs save
// files) and can not be created if the file doesn't exist yet.
func watchBuffer(b *buf.Buffer) {
	if fakebuf(b.Name) {
		return
	}
	path := b.Path()
	err := Wnd.fileWatcher.Add(filepath.Dir(path))
	if err != nil {
		fmt.Fprintf(os.Stderr, "could not watch %s: %v\n", filepath.Dir(path), err)
	}
	// Writes to the target of a symlink aren't reported by the directory
	// containing the symlink.
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		_ = Wnd.fileWatcher.Add(path)
	}
}

func EditFind(rel2dir, path string, warp bool, create bool) (*Editor, error) {
	abspath := util.ResolvePath(rel2dir, path)

	//println("Relative", abspath, rel2dir)
	dir := filepath.Dir(abspath)
	name := filepath.Base(abspath)

	for _, col := range Wnd.cols.cols {
		for _, ed := range col.editors {
			if ((ed.bodybuf.Name == name) || (ed.bodybuf.Name == name+"/")) && (ed.bodybuf.Dir == dir) {
				if ed.size < ed.MinHeight()*3 {
					Wnd.GrowEditor(col, ed, nil)
				}
				if warp {
					ed.Warp()
				}
				return ed, nil
			}
		}
	}

	if !create && (len(path) > 0) && (path[0] == '+') {
		return nil, fmt.Errorf("Editor %s not found (and create == false)", path)
	}

	return HeuristicOpen(abspath, true, create)
}

func HeuristicOpen(path string, warp bool, create bool) (*Editor, error) {
	ed, err := editOpen(path, create)
	if err != nil {
		return nil, err
	}

	Log(ed.edid, LOP_NEW, ed.bodybuf)

	HeuristicPlaceEditor(ed, warp)

	return ed, nil
}

func HeuristicPlaceEditor(ed *Editor, warp bool) {
	if len(Wnd.cols.cols) == 0 {
		Wnd.cols.AddAfter(NewCol(&Wnd, Wnd.cols.r), -1, 0.4)
	}

	var col *Col = nil

	if ed.bodybuf.Name[0] == '+' {
		col = Wnd.cols.cols[len(Wnd.cols.cols)-1]
	} else {
		if activeEditor != nil {
			if activeEditor.Column() != nil {
				col = activeEditor.Column()
			}
		} else if activeCol != nil {
			col = activeCol
		}

		if col == nil {
			col = Wnd.cols.cols[0]
		}
	}

	alreadyThere := func(col *Col) bool {
		if ed.bodybuf != nil {
			for _, e := range col.editors {
				if e.bodybuf == ed.bodybuf {
					return true
				}
			}
		}
		return false
	}

	if alreadyThere(col) {
		for _, c := range Wnd.cols.cols {
			if col != c && !alreadyThere(c) {
				col = c
				break
			}
		}
	}

	if len(col.editors) <= 0 {
		col.AddAfter(ed, -1, -1, true)
	} else {
		emptyed := col.editors[0]
		biged := col.editors[0]
		lh := biged.sfr.Fr.Font.Metrics().Height.Floor()

		for _, ced := range col.editors {
			if ced.Height() >= biged.Height()-lh {
				biged = ced
			}

			if (ced.Height() - ced.UsedHeight()) >= (emptyed.Height() - emptyed.UsedHeight() - lh) {
				emptyed = ced
			}
		}

		el := (emptyed.Height() - emptyed.UsedHeight()) / lh
		bl := (biged.Height() / lh)
		if (el > 15) || ((el > 3) && (el > bl/2)) {
			col.AddAfter(ed, col.IndexOf(emptyed), emptyed.sfr.Fr.LimitY(), true)
		} else {
			col.AddAfter(ed, col.IndexOf(biged), -1, true)
		}
	}

	Wnd.FlushImage()
	if warp {
		ed.Warp()
	}
}

func Warnfull(bufname, msg string, clear bool, selectit bool) {
	ed, err := EditFind(Wnd.tagbuf.Dir, bufname, false, true)
	if err != nil {
		fmt.Printf("Warn: %s (additionally error %s while displaying this warning)\n", msg, err.Error())
	} else {
		ed.sfr.Fr.SelColor = 0
		if clear {
			ed.sfr.Fr.Sel.S = 0
		} else {
			ed.sfr.Fr.Sel.S = ed.bodybuf.Size()
		}
		ed.sfr.Fr.Sel.E = ed.bodybuf.Size()

		s := ed.sfr.Fr.Sel.S
		ed.bodybuf.Replace([]rune(msg), &ed.sfr.Fr.Sel, true, nil, 0)
		if selectit {
			ed.sfr.Fr.Sel.S = s
		}

		ed.BufferRefresh()
	}
}

// Warn user about error
func Warn(msg string) {
	Warnfull("+Error", msg, false, false)
}

func Warndir(dir, msg string) {
	Warnfull(filepath.Join(dir, "+Error"), msg, false, false)
}

func WarnMsg(dir, msg string, selectit bool) func() {
	return func() {
		if dir != "" {
			Warnfull(filepath.Join(dir, "+Error"), msg, false, selectit)
		} else {
			Warnfull("+Error", msg, false, selectit)
		}
	}
}
