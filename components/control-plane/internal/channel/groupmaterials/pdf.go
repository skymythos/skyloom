package groupmaterials

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func (p Parser) pdf(ctx context.Context, body []byte) ([]gc.MaterialSection, bool, error) {
	path, clean, err := tempInput(body)
	if err != nil {
		return nil, false, err
	}
	defer clean()
	info, err := command(ctx, "pdfinfo", path)
	if err != nil {
		return nil, false, err
	}
	count, err := pdfPages(string(info))
	if err != nil {
		return nil, false, err
	}
	raw, err := command(ctx, "pdftotext", path)
	if err != nil {
		return nil, false, err
	}
	return p.pdfTextPages(ctx, path, strings.Split(string(raw), "\f"), count)
}

func (p Parser) pdfTextPages(ctx context.Context, path string, pages []string, count int) ([]gc.MaterialSection, bool, error) {
	var parts []gc.MaterialSection
	partial := false
	for i := range count {
		text := ""
		if i < len(pages) {
			text = strings.TrimSpace(pages[i])
		}
		if text != "" {
			parts = append(parts, gc.MaterialSection{Location: fmt.Sprintf("PDF 第 %d 页", i+1), Text: text})
			continue
		}
		if i >= 5 {
			partial = true
			continue
		}
		ocr, _, e := p.pdfOCR(ctx, path, i+1)
		if e != nil {
			if errors.Is(e, ErrRetry) || ctx.Err() != nil {
				return nil, false, e
			}
			partial = true
			continue
		}
		parts = append(parts, ocr...)
		partial = true
	}
	out, limited, e := boundedSections(parts)
	return out, partial || limited, e
}

func pdfPages(info string) (int, error) {
	for line := range strings.SplitSeq(info, "\n") {
		if v, ok := strings.CutPrefix(line, "Pages:"); ok {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 1 || n > 40 {
				return 0, ErrLimit
			}
			return n, nil
		}
	}
	return 0, ErrInvalid
}

func (p Parser) pdfOCR(ctx context.Context, input string, page int) ([]gc.MaterialSection, bool, error) {
	body, err := renderedPage(input, page)
	if err != nil {
		if _, err = command(ctx, "pdftoppm", input); err != nil {
			return nil, false, err
		}
		body, err = renderedPage(input, page)
	}
	if err != nil {
		return nil, false, err
	}
	image, clean, err := tempInput(body)
	if err != nil {
		return nil, false, err
	}
	defer clean()
	return p.ocr(ctx, image, fmt.Sprintf("PDF 第 %d 页 OCR（未解释图形）", page))
}
func renderedPage(input string, page int) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(input))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	names, err := fs.Glob(root.FS(), "page-*.png")
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		number := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(name), "page-"), ".png")
		n, e := strconv.Atoi(number)
		if e == nil && n == page {
			f, e := root.Open(name)
			if e != nil {
				return nil, e
			}
			defer func() { _ = f.Close() }()
			body, e := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
			if len(body) > MaxFileBytes {
				return nil, ErrLimit
			}
			return body, e
		}
	}
	return nil, ErrInvalid
}

func legacyWord(ctx context.Context, body []byte) ([]gc.MaterialSection, bool, error) {
	path, clean, err := tempInput(body)
	if err != nil {
		return nil, false, err
	}
	defer clean()
	raw, err := command(ctx, "antiword", path)
	if err != nil {
		return nil, false, err
	}
	return boundedSections(paragraphs(string(raw), "DOC 文本行"))
}

func legacyExcel(ctx context.Context, body []byte) ([]gc.MaterialSection, bool, error) {
	path, clean, err := tempInput(body)
	if err != nil {
		return nil, false, err
	}
	defer clean()
	raw, err := command(ctx, "xls2csv", path)
	if err != nil {
		return nil, false, err
	}
	// 旧 XLS 工具仅给出文本数据块，不能将块编号伪称为供应商原工作表名。
	parts, _, err := boundedSections(paragraphs(string(raw), "XLS 导出数据行（未保留工作表名）"))
	return parts, true, err
}
