package groupmaterials

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

type workbook struct {
	Sheets []struct {
		Name string `xml:"name,attr"`
		ID   string `xml:"id,attr"`
	} `xml:"sheets>sheet"`
}
type relationships struct {
	Items []struct {
		ID     string `xml:"Id,attr"`
		Target string `xml:"Target,attr"`
		Mode   string `xml:"TargetMode,attr"`
	} `xml:"Relationship"`
}
type sheetCell struct {
	Ref     string `xml:"r,attr"`
	Type    string `xml:"t,attr"`
	Style   string `xml:"s,attr"`
	Value   string `xml:"v"`
	Formula string `xml:"f"`
	Inline  struct {
		Text string `xml:"t"`
	} `xml:"is"`
}

func excel(body []byte) ([]gc.MaterialSection, bool, error) {
	z, err := openOffice(body)
	if err != nil {
		return nil, false, err
	}
	book, links, err := workbookParts(z)
	if err != nil {
		return nil, false, err
	}
	shared, err := sharedStrings(z)
	if err != nil {
		return nil, false, err
	}
	var parts []gc.MaterialSection
	partial := len(book.Sheets) > 20
	for _, s := range book.Sheets[:min(len(book.Sheets), 20)] {
		name := links[s.ID]
		raw, e := z.read(name)
		if e != nil {
			return nil, false, e
		}
		cells, limited, e := readCells(raw, s.Name, shared)
		if e != nil {
			return nil, false, e
		}
		parts = append(parts, cells...)
		partial = partial || limited
	}
	out, limited, err := boundedSections(parts)
	return out, partial || limited, err
}

func workbookParts(z officeArchive) (workbook, map[string]string, error) {
	var b workbook
	var r relationships
	raw, err := z.read("xl/workbook.xml")
	if err != nil || xml.Unmarshal(raw, &b) != nil {
		return b, nil, ErrInvalid
	}
	raw, err = z.read("xl/_rels/workbook.xml.rels")
	if err != nil || xml.Unmarshal(raw, &r) != nil {
		return b, nil, ErrInvalid
	}
	links := map[string]string{}
	for _, item := range r.Items {
		if item.Mode == "External" {
			continue
		}
		name := path.Clean(path.Join("xl", item.Target))
		if strings.HasPrefix(item.Target, "/xl/") {
			name = strings.TrimPrefix(item.Target, "/")
		}
		if strings.HasPrefix(name, "xl/worksheets/") {
			links[item.ID] = name
		}
	}
	return b, links, nil
}

func sharedStrings(z officeArchive) ([]string, error) {
	if z["xl/sharedStrings.xml"] == nil {
		return nil, nil
	}
	raw, err := z.read("xl/sharedStrings.xml")
	if err != nil {
		return nil, err
	}
	var data struct {
		Items []struct {
			Text string `xml:"t"`
			Runs []struct {
				Text string `xml:"t"`
			} `xml:"r"`
		} `xml:"si"`
	}
	if xml.Unmarshal(raw, &data) != nil {
		return nil, ErrInvalid
	}
	var out []string
	for _, item := range data.Items {
		var text strings.Builder
		text.WriteString(item.Text)
		for _, run := range item.Runs {
			text.WriteString(run.Text)
		}
		out = append(out, text.String())
	}
	return out, nil
}

func readCells(raw []byte, sheet string, shared []string) ([]gc.MaterialSection, bool, error) {
	d := xml.NewDecoder(bytes.NewReader(raw))
	var out []gc.MaterialSection
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out, false, nil
		}
		if err != nil {
			return nil, false, ErrInvalid
		}
		t, ok := token.(xml.StartElement)
		if !ok || t.Name.Local != "c" {
			continue
		}
		c, text, e := decodeCell(d, t, shared)
		if e != nil {
			return nil, false, e
		}
		if text != "" {
			out = append(out, gc.MaterialSection{Location: sheet + "!" + c.Ref, Text: text})
		}
		if len(out) >= 5000 {
			return out, true, nil
		}
	}
}

func cellText(c sheetCell, shared []string) (string, error) {
	v := c.Value
	switch c.Type {
	case "s":
		i, err := strconv.Atoi(v)
		if err != nil || i < 0 || i >= len(shared) {
			return "", ErrInvalid
		}
		v = shared[i]
	case "inlineStr":
		v = c.Inline.Text
	}
	if c.Formula != "" {
		v = fmt.Sprintf("公式=%s；缓存值=%s（未重算）", c.Formula, v)
	}
	if c.Style != "" && c.Style != "0" {
		v += "（原格式索引 " + c.Style + "，数值未转换单位/日期）"
	}
	return v, nil
}

func decodeCell(d *xml.Decoder, t xml.StartElement, shared []string) (sheetCell, string, error) {
	var c sheetCell
	if d.DecodeElement(&c, &t) != nil {
		return c, "", ErrInvalid
	}
	text, err := cellText(c, shared)
	return c, text, err
}
