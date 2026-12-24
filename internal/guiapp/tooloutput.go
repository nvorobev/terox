package guiapp

import (
	"bytes"
	"io"
	"regexp"
	"strings"
)

var ansiSequence = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// toolOutput receives the output of a CLI command twice: as the plain
// transcript the terminal would show, and as ordered blocks where each table
// is data. It implements render.TableSink.
type toolOutput struct {
	generation   uint64
	fileChecksum string
	text         bytes.Buffer
	blocks       []ToolBlock
}

func (o *toolOutput) FilePreview(sum string) { o.fileChecksum = sum }

func (o *toolOutput) Write(p []byte) (int, error) {
	o.text.Write(p)
	chunk := ansiSequence.ReplaceAllString(string(p), "")
	if last := len(o.blocks) - 1; last >= 0 && o.blocks[last].Kind == "text" {
		o.blocks[last].Text += chunk
	} else {
		o.blocks = append(o.blocks, ToolBlock{Kind: "text", Text: chunk})
	}
	return len(p), nil
}

func (o *toolOutput) AddTable(header []string, rows [][]string) {
	block := ToolBlock{Kind: "table", Columns: make([]string, len(header)), Rows: make([][]string, len(rows))}
	for i, name := range header {
		block.Columns[i] = ansiSequence.ReplaceAllString(name, "")
	}
	for i, row := range rows {
		block.Rows[i] = make([]string, len(row))
		for j, cell := range row {
			block.Rows[i][j] = ansiSequence.ReplaceAllString(cell, "")
		}
	}
	o.blocks = append(o.blocks, block)
}

func (o *toolOutput) TableText() io.Writer { return &o.text }

func (o *toolOutput) response(selector string) ToolResponse {
	blocks := make([]ToolBlock, 0, len(o.blocks))
	for _, block := range o.blocks {
		if block.Kind == "text" {
			block.Text = strings.Trim(block.Text, "\n")
			if strings.TrimSpace(block.Text) == "" {
				continue
			}
		}
		blocks = append(blocks, block)
	}
	return ToolResponse{Generation: o.generation, FileChecksum: o.fileChecksum, Text: o.text.String(), Selector: selector, Blocks: blocks}
}
