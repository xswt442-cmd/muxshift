// The rename dialog gives a scene or a source the person's own display name.
// It is one field and two buttons, opened from the pencil on a row; committing
// writes the name through Core, which trims it and treats an empty value as
// "use the automatic name".
package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/core"
)

const maxDisplayNameRunes = 80

func cappedDisplayName(name string) string {
	name = strings.TrimSpace(name)
	runes := []rune(name)
	if len(runes) > maxDisplayNameRunes {
		return string(runes[:maxDisplayNameRunes])
	}
	return name
}

func (a *appState) sourceNameConflict(id core.SourceID, draft string) bool {
	draft = cappedDisplayName(draft)
	if draft == "" {
		return false
	}
	for _, it := range a.items {
		if it.source.ID == id {
			continue
		}
		name := it.source.Name
		if name == "" {
			name = it.persistedName
		}
		if name != "" && strings.EqualFold(cappedDisplayName(name), draft) {
			return true
		}
	}
	return false
}

func (a *appState) renameFeedback() string {
	if a.renameKind == renameSource && a.sourceNameConflict(core.SourceID(a.renameID), a.renameText) {
		return a.tr("Another source already has this name.", "另一来源已使用此名称。")
	}
	return ""
}

// renameTarget says which kind of object the rename dialog edits.
type renameTarget int

const (
	renameNone renameTarget = iota
	renameScene
	renameSource
)

// openRenameScene opens the dialog on one scene, starting from its current name.
func (a *appState) openRenameScene(id core.SceneID) {
	name := ""
	if scene, err := a.session.Scene(id); err == nil {
		name = scene.Name
	}
	a.renameOpen = true
	a.renameKind = renameScene
	a.renameID = string(id)
	a.renameText = name
	if a.renameTextSig != nil {
		a.renameTextSig.Set(name)
	}
	if a.renameOpenSig != nil {
		a.renameOpenSig.Set(true)
	}
}

// openRenameSource opens the dialog on one source, starting from its current
// user-set name (empty when it has none).
func (a *appState) openRenameSource(id core.SourceID) {
	name := ""
	if src, err := a.session.Source(id); err == nil {
		name = src.Name
	}
	a.renameOpen = true
	a.renameKind = renameSource
	a.renameID = string(id)
	a.renameText = name
	if a.renameTextSig != nil {
		a.renameTextSig.Set(name)
	}
	if a.renameOpenSig != nil {
		a.renameOpenSig.Set(true)
	}
}

// closeRename dismisses the dialog without applying anything.
func (a *appState) closeRename() {
	a.renameOpen = false
	a.renameKind = renameNone
	a.renameID = ""
	a.renameText = ""
	if a.renameTextSig != nil {
		a.renameTextSig.Set("")
	}
	if a.renameOpenSig != nil {
		a.renameOpenSig.Set(false)
	}
}

// refreshItemSource copies a renamed source back into its card, so the list and
// the mixer show the new name without waiting for the next reload.
func (a *appState) refreshItemSource(id core.SourceID) {
	src, err := a.session.Source(id)
	if err != nil {
		return
	}
	if it := a.itemOf(id); it != nil {
		it.source = src
		it.persistedName = src.Name
	}
}

// confirmRename applies the field. An empty field clears the name, so the
// display falls back to the automatic label; Core does the trimming and capping.
func (a *appState) confirmRename() {
	if feedback := a.renameFeedback(); feedback != "" {
		a.invalidate()
		return
	}
	var err error
	switch a.renameKind {
	case renameScene:
		err = a.session.RenameScene(core.SceneID(a.renameID), a.renameText)
	case renameSource:
		id := core.SourceID(a.renameID)
		if err = a.session.RenameSource(id, a.renameText); err == nil {
			a.refreshItemSource(id)
		}
	default:
		a.closeRename()
		return
	}
	if err != nil {
		a.lastErr = safeOpenError(err)
		a.invalidate()
		return
	}
	a.closeRename()
	a.apply()
	a.saveSession()
	a.invalidate()
}

// renameDialog is the modal itself, on the same primitives as addSourceDialog.
func (a *appState) renameDialog() {
	ui.DialogBase(a.renameOpenSig, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.55)))
		panel.Style(
			s.Background(colorPanel2), s.BorderWidth(1), s.BorderColor(colorLine),
			s.Radius(radiusLg), s.Padding(spaceXl), s.Gap(spaceMd),
			s.Shadow(s.BoxShadow{X: 0, Y: 20, Blur: 48, Spread: 0, Color: shadowDialog}),
		)
		panel.Children(func() { a.renamePanel() })
	})
}

// renamePanel is the dialog's body.
func (a *appState) renamePanel() {
	title := a.tr("Rename scene", "重命名场景")
	if a.renameKind == renameSource {
		title = a.tr("Rename source", "重命名来源")
	}
	submit := func() {
		a.renameText = a.renameTextSig.Peek()
		a.confirmRename()
	}
	ui.Column().Style(s.Gap(spaceSm), s.MinWidth(360), s.MaxWidth(420)).Children(func() {
		ui.Text(title).Style(s.FontSize(textTitle), s.FontWeight(600), s.TextColor(colorText))
		field := a.field(a.renameTextSig).
			Placeholder(a.tr("leave empty for the automatic name", "留空则使用自动名称")).
			MaxLength(maxDisplayNameRunes).
			OnSubmit(submit)
		field.Style(a.fieldStyle(s.Width(s.Percent(100)))...).
			OnChange(func() { a.renameText = a.renameTextSig.Peek() })
		ui.Text(func() string {
			a.uiRev.Get()
			if feedback := a.renameFeedback(); feedback != "" {
				return feedback
			}
			return a.tr("Up to 80 characters. Leave empty for the automatic name.",
				"最多 80 个字符。留空将使用自动名称。")
		}).Style(s.FontSize(textMicro), s.FontWeight(400), s.TextColor(func() s.Color {
			a.uiRev.Get()
			if a.renameFeedback() != "" {
				return colorBad
			}
			return colorDim
		}))
		ui.Row().Style(s.Gap(spaceSm), s.Width(s.Percent(100)), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Grow(1))
			a.secondaryButton("rename-cancel", a.tr("Cancel", "取消"), 88, true, func() {
				a.closeRename()
			})
			a.primaryButton("rename-confirm", a.tr("OK", "确定"), 88, true, func() {
				submit()
			})
		})
	})
}
