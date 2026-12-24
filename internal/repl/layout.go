package repl

import "fmt"

// Map physical key positions, not transliterations.
var cyr2lat = map[rune]rune{
	'й': 'q', 'ц': 'w', 'у': 'e', 'к': 'r', 'е': 't', 'н': 'y', 'г': 'u',
	'ш': 'i', 'щ': 'o', 'з': 'p', 'х': '[', 'ъ': ']',
	'ф': 'a', 'ы': 's', 'в': 'd', 'а': 'f', 'п': 'g', 'р': 'h', 'о': 'j',
	'л': 'k', 'д': 'l', 'ж': ';', 'э': '\'',
	'я': 'z', 'ч': 'x', 'с': 'c', 'м': 'v', 'и': 'b', 'т': 'n', 'ь': 'm',
	'б': ',', 'ю': '.', 'ё': '`',
	'Й': 'Q', 'Ц': 'W', 'У': 'E', 'К': 'R', 'Е': 'T', 'Н': 'Y', 'Г': 'U',
	'Ш': 'I', 'Щ': 'O', 'З': 'P', 'Х': '{', 'Ъ': '}',
	'Ф': 'A', 'Ы': 'S', 'В': 'D', 'А': 'F', 'П': 'G', 'Р': 'H', 'О': 'J',
	'Л': 'K', 'Д': 'L', 'Ж': ':', 'Э': '"',
	'Я': 'Z', 'Ч': 'X', 'С': 'C', 'М': 'V', 'И': 'B', 'Т': 'N', 'Ь': 'M',
	'Б': '<', 'Ю': '>', 'Ё': '~',
}

func convertLayoutRune(r rune) rune {
	if t, ok := cyr2lat[r]; ok {
		return t
	}
	return r
}

// ConvertLayout maps Cyrillic keystrokes to their Latin keyboard positions.
func ConvertLayout(s string) string {
	out := []rune(s)
	changed := false
	for i, r := range out {
		if t := convertLayoutRune(r); t != r {
			out[i] = t
			changed = true
		}
	}
	if !changed {
		return s
	}
	return string(out)
}

func (r *REPL) doLayout(args []string) error {
	cur := r.cfg.AutoKeymapEnabled()
	on, err := parseOnOff(args, cur)
	if err != nil {
		return fmt.Errorf("\\layout: %w", err)
	}
	r.cfg.AutoKeymap = &on
	note := ""
	// Automatic layout correction is available only in the interactive Tea editor.
	if on && !r.useTeaEditor {
		note = " — note: takes effect only in the tea editor (current: readline; set editor: tea or TEROX_EDITOR=tea)"
	}
	if err := r.cfg.Save(); err != nil {
		r.output().Printf("auto_keymap %s for this session (could not save: %v)%s\n", onOff(on), err, note)
		return nil
	}
	r.output().Printf("auto_keymap (Cyrillic→Latin) %s (saved)%s\n", onOff(on), note)
	return nil
}
