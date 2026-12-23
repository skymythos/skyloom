package groupmaterials

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

type officeArchive map[string]*zip.File

// 只在内存读取 OOXML；总展开体积先检查，外部关系和宏从不执行。
func openOffice(body []byte) (officeArchive, error) {
	z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, ErrInvalid
	}
	if len(z.File) > 2000 {
		return nil, ErrLimit
	}
	out := officeArchive{}
	var total uint64
	for _, f := range z.File {
		total += f.UncompressedSize64
		if total > 32<<20 || f.UncompressedSize64 > 8<<20 || out[f.Name] != nil {
			return nil, ErrLimit
		}
		out[f.Name] = f
	}
	return out, nil
}

func (z officeArchive) read(name string) ([]byte, error) {
	f := z[name]
	if f == nil {
		return nil, ErrInvalid
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(io.LimitReader(r, 8<<20+1))
}

func word(body []byte) ([]gc.MaterialSection, bool, error) {
	z, err := openOffice(body)
	if err != nil {
		return nil, false, err
	}
	raw, err := z.read("word/document.xml")
	if err != nil {
		return nil, false, err
	}
	parts, partial, err := wordParagraphs(raw)
	for name := range z {
		if strings.HasPrefix(name, "word/media/") || strings.Contains(name, "footnotes") || strings.Contains(name, "endnotes") {
			partial = true
		}
	}
	return parts, partial, err
}

func wordParagraphs(raw []byte) ([]gc.MaterialSection, bool, error) {
	d := xml.NewDecoder(bytes.NewReader(raw))
	var parts []gc.MaterialSection
	var text strings.Builder
	index := 0
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, false, ErrInvalid
		}
		switch t := token.(type) {
		case xml.StartElement:
			index, err = wordStart(d, t, &text, index)
			if err != nil {
				return nil, false, err
			}
		case xml.EndElement:
			if t.Name.Local == "p" {
				parts = append(parts, gc.MaterialSection{Location: fmt.Sprintf("Word 段落 %d", index), Text: text.String()})
			}
		}
	}
	return boundedSections(parts)
}

func wordToken(d *xml.Decoder, t xml.StartElement, text *strings.Builder) error {
	switch t.Name.Local {
	case "t":
		var v string
		if d.DecodeElement(&v, &t) != nil {
			return ErrInvalid
		}
		text.WriteString(v)
	case "tab":
		text.WriteString("\t")
	case "br":
		text.WriteString("\n")
	}
	return nil
}

func wordStart(d *xml.Decoder, t xml.StartElement, text *strings.Builder, index int) (int, error) {
	if t.Name.Local == "p" {
		index++
		text.Reset()
	}
	return index, wordToken(d, t, text)
}
