package sessionstore

import "sort"

// CloneSceneLayout owns the layout's nested slice.
func CloneSceneLayout(layout SceneLayout) SceneLayout {
	layout.LayoutOrder = append([]string(nil), layout.LayoutOrder...)
	return layout
}

func sortStrings(values []string) {
	sort.Strings(values)
}

func sortStageEdits(edits []StageEdits) {
	sort.Slice(edits, func(i, j int) bool { return edits[i].Scene < edits[j].Scene })
}
