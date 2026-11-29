// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package officecanvas

import (
	"strings"
	"testing"
)

// The items of a flex row on one baseline are boxes of their own: a pill's
// label and the arrow a few pixels after it were one text box, so an editable
// slide drew the arrow inside the pill. Words of one element, and the inline
// elements within it, stay one box.
func TestFlexItemsAreSeparateTextBoxes(t *testing.T) {
	pg, _ := record(t, `<html><body style="margin:0;font:20px/1.5 sans-serif"><div style="display:flex;gap:10px;align-items:center;margin:10px"><div style="border:2px solid #000;padding:5px 16px">Poste</div><div style="width:24px;text-align:center">→</div><div style="border:2px solid #000;padding:5px 16px">Meso <b>bold</b></div></div></body></html>`)
	boxes := textBoxes(pg)
	if len(boxes) != 3 || boxes[0] != "Poste" || boxes[1] != "→" || !strings.HasPrefix(boxes[2], "Meso") || !strings.Contains(boxes[2], "bold") {
		t.Errorf("text boxes %q, want the two labels and the arrow apart, the label's bold word with its label", boxes)
	}
}

func textBoxes(pg Page) []string {
	var boxes []string
	for _, s := range pg.Shapes {
		if s.Kind != KindText {
			continue
		}
		var line []string
		for _, r := range s.Runs {
			line = append(line, r.Text)
		}
		boxes = append(boxes, strings.Join(line, "|"))
	}
	return boxes
}
