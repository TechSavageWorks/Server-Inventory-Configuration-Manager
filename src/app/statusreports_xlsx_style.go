package main

import (
	"fmt"
	"strings"
)

// The two body styles in each pair alternate down the table. Status cells
// keep their text as well as the same semantic colors as the other reports.
const (
	xlNormal = iota
	xlBody
	xlBodyAlt
	xlBold
	xlBoldAlt
	xlLabel
	xlTitle
	xlSection
	xlHeader
	xlLink
	xlHome
	xlGood
	xlWarn
	xlBad
	xlLive
)

func xlTone(tone string, fallback int) int {
	switch tone {
	case srGood:
		return xlGood
	case srWarn:
		return xlWarn
	case srBad:
		return xlBad
	case srLive:
		return xlLive
	}
	return fallback
}

func srXLSXStyles(accent string) string {
	styles := [...]struct {
		ink, fill       string
		size            int
		bold, underline bool
	}{
		xlNormal:  {"122C45", "FFFFFF", 11, false, false},
		xlBody:    {"122C45", "FFFFFF", 11, false, false},
		xlBodyAlt: {"122C45", "F1F6FA", 11, false, false},
		xlBold:    {"122C45", "FFFFFF", 11, true, false},
		xlBoldAlt: {"122C45", "F1F6FA", 11, true, false},
		xlLabel:   {"486078", "F1F6FA", 11, true, false},
		xlTitle:   {"FFFFFF", "122C45", 16, true, false},
		xlSection: {"FFFFFF", "122C45", 12, true, false},
		xlHeader:  {"FFFFFF", accent, 11, true, false},
		xlLink:    {"06685F", "EBF7F5", 11, true, true},
		xlHome:    {"FFFFFF", accent, 11, true, true},
		xlGood:    {"12624D", "DFF5EB", 11, true, false},
		xlWarn:    {"864908", "FFF1D6", 11, true, false},
		xlBad:     {"9A2638", "FCE8EC", 11, true, false},
		xlLive:    {"184F94", "E4F0FF", 11, true, false},
	}
	var fonts, fills, xfs strings.Builder
	fills.WriteString(`<fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill>`)
	for i, style := range styles {
		fonts.WriteString(`<font><name val="Calibri"/>`)
		if style.bold {
			fonts.WriteString(`<b/>`)
		}
		if style.underline {
			fonts.WriteString(`<u/>`)
		}
		fmt.Fprintf(&fonts, `<color rgb="FF%s"/><sz val="%d"/></font>`, style.ink, style.size)
		if i == xlNormal {
			xfs.WriteString(`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>`)
			continue
		}
		fmt.Fprintf(&fills, `<fill><patternFill patternType="solid"><fgColor rgb="FF%s"/><bgColor indexed="64"/></patternFill></fill>`, style.fill)
		fmt.Fprintf(&xfs, `<xf numFmtId="0" fontId="%d" fillId="%d" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1"><alignment horizontal="left" vertical="center" indent="1" wrapText="1"/></xf>`, i, i+1)
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
<fonts count="%d">%s</fonts><fills count="%d">%s</fills>
<borders count="2"><border/><border><bottom style="thin"><color rgb="FFDCE6EF"/></bottom></border></borders>
<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>
<cellXfs count="%d">%s</cellXfs>
<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles>
</styleSheet>`, len(styles), fonts.String(), len(styles)+1, fills.String(), len(styles), xfs.String())
}
