package agent

import (
	"charm.land/lipgloss/v2"

	"github.com/keshon/gektor/pkg/tui/components/popup"
	"github.com/keshon/gektor/pkg/tui/screen"
)

const (
	colorDim                = screen.ColorDim
	colorSuccess            = screen.ColorSuccess
	colorError              = screen.ColorError
	colorAccent             = screen.ColorAccent
	colorWarning            = screen.ColorWarning
	colorUser               = screen.ColorUser
	colorPopupText          = screen.ColorPopupText
	colorPopupBackground    = screen.ColorPopupBackground
	colorPopupBorder        = screen.ColorPopupBorder
	colorSelectedText       = screen.ColorSelectedText
	colorSelectedBackground = screen.ColorSelectedBackground
	colorDisabledText       = screen.ColorDisabledText
	colorDisabledNumber     = screen.ColorDisabledNumber
	colorDisabledLabel      = screen.ColorDisabledLabel
	colorNumberText         = screen.ColorNumberText
	colorNumberBackground   = screen.ColorNumberBackground
	colorActionBackground   = screen.ColorActionBackground
	colorMode               = screen.ColorMode
	colorReady              = screen.ColorReady
	colorBusy               = screen.ColorBusy
	colorFailed             = screen.ColorFailed
	colorSecondaryText      = screen.ColorSecondaryText
	colorPopupError         = screen.ColorPopupError
	colorSearchMatch        = screen.ColorSearchMatch
)

type styles = screen.Styles

func defaultStyles() styles                                         { return screen.DefaultStyles() }
func currentPalette() *screen.Palette                               { return screen.CurrentPalette() }
func setTheme(name string)                                          { screen.SetTheme(name) }
func themeColor(token string) string                                { return screen.Color(token) }
func popupStyles() (lipgloss.Style, lipgloss.Style, lipgloss.Style) { return screen.PopupStyles() }
func (m *Model) shortcutStyles() popup.ShortcutStyles {
	return popup.ShortcutStyles{
		Key:    lipgloss.NewStyle().Foreground(lipgloss.Color(themeColor(colorPopupText))).Bold(true),
		Action: m.styles.Dim,
	}
}
