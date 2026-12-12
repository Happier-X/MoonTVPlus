package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type categoryTree struct {
	parents          []catalogOption
	children         map[string][]catalogOption
	selected, parent string
}

func phoneCategories(items []catalogOption, preferred string, short bool) categoryTree {
	tree := categoryTree{children: map[string][]catalogOption{}}
	byID := map[string]catalogOption{}
	for _, v := range items {
		if v.ID != "" {
			byID[v.ID] = v
		}
	}
	for _, v := range items {
		if v.ID == "" {
			continue
		}
		if _, ok := byID[v.PID]; v.PID != "0" && ok && v.ID != v.PID {
			tree.children[v.PID] = append(tree.children[v.PID], v)
		} else {
			tree.parents = append(tree.parents, v)
		}
	}
	if len(tree.parents) == 0 {
		return tree
	}
	tree.parent = tree.parents[0].ID
	tree.selected = tree.first(tree.parent)
	if item, ok := byID[preferred]; ok {
		tree.parent = item.ID
		if _, ok := byID[item.PID]; ok && item.PID != "0" {
			tree.parent = item.PID
		}
		tree.selected = tree.first(item.ID)
	}
	if len(tree.children) == 0 || short && len(tree.parents) == 1 {
		if len(tree.parents) == 1 {
			tree.parents = append(tree.parents, tree.children[tree.parent]...)
		}
		if preferred != "" && byID[preferred].ID != "" {
			tree.selected = preferred
		}
		tree.children = nil
	}
	return tree
}
func (tree categoryTree) first(parent string) string {
	if sub := tree.children[parent]; len(sub) > 0 {
		return sub[0].ID
	}
	return parent
}
func (tree categoryTree) render(selected *ui.Signal[string]) {
	parent := ui.NewSignal(tree.parent)
	strip := func(label string, items []catalogOption, active *ui.Signal[string], pick func(string)) {
		if len(items) == 0 {
			return
		}
		ui.Text(label).Style(mutedStyle, s.FontSize(12))
		ui.Row().Style(rowStyle, s.Overflow(s.ScrollX)).Children(func() {
			for _, item := range items {
				button := ui.Button(item.Name).Style(s.Shrink(0), s.Height(36)).Disabled(func() bool { return active.Get() == item.ID }).OnClick(func() { pick(item.ID) })
				ui.Effect(func() {
					if active.Get() == item.ID {
						button.ScrollIntoView(ui.ScrollIntoViewOptions{})
					}
				})
			}
		})
	}
	if tree.children == nil {
		strip("分类", tree.parents, selected, func(id string) { selected.Set(id) })
		return
	}
	strip("类型", tree.parents, parent, func(id string) { parent.Set(id); selected.Set(tree.first(id)) })
	ui.Dynamic(func() { strip("分类", tree.children[parent.Get()], selected, func(id string) { selected.Set(id) }) })
}
