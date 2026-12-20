// Package groupmaterials 固定受权群附件的原文、解析结果和本次任务输入，不授予模型执行权限。
package groupmaterials

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	_ "golang.org/x/image/webp"
	"image"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

const MaxFileBytes = 8 << 20
const MaxTextBytes = 64 << 10
const ParserVersion = "lark-materials-v1"

var ErrLimit = errors.New("material.limit_exceeded")
var ErrUnavailable = errors.New("material.parser_unavailable")
var ErrInvalid = errors.New("material.invalid")
var ErrWaiting = errors.New("material.processing")
var ErrSourceUnavailable = errors.New("material.source_unavailable")

type Parser struct{ OCRLanguages string }

// Parse 使用本地受限解析器，不调用平台或上传者模型；来源位置必须来自实际解析结果。
func (p Parser) Parse(ctx context.Context, m gc.Material, body []byte) gc.Material {
	m.ParserVersion = ParserVersion
	m.Digest = gc.Digest(body)
	m.MediaType = http.DetectContentType(body)
	if len(body) > MaxFileBytes {
		return failed(m, "size_limit")
	}
	parts, partial, err := p.extract(ctx, m, body)
	if err != nil {
		return failed(m, parserFailure(err))
	}
	m.Sections = parts
	m.State = "ready"
	if partial {
		m.State = "partial"
		m.FailureCode = "content_partially_extracted"
	}
	if len(parts) == 0 {
		return failed(m, "no_readable_content")
	}
	return m
}

func (p Parser) extract(ctx context.Context, m gc.Material, body []byte) ([]gc.MaterialSection, bool, error) {
	ext := strings.ToLower(filepath.Ext(m.Name))
	if bytes.HasPrefix(body, []byte("%PDF-")) {
		return p.pdf(ctx, body)
	}
	if m.Kind == "image" || slices.Contains([]string{".png", ".jpg", ".jpeg", ".webp"}, ext) {
		return p.picture(ctx, body)
	}
	switch ext {
	case ".docx":
		return word(body)
	case ".xlsx":
		return excel(body)
	case ".doc":
		return legacyWord(ctx, body)
	case ".xls":
		return legacyExcel(ctx, body)
	default:
		return nil, false, ErrInvalid
	}
}

func failed(m gc.Material, code string) gc.Material {
	m.State = "failed"
	m.FailureCode = code
	return m
}
func parserFailure(err error) string {
	switch {
	case errors.Is(err, ErrRetry):
		return "processing_retry"
	case errors.Is(err, ErrLimit):
		return "parse_limit"
	case errors.Is(err, ErrUnavailable):
		return "parser_unavailable"
	default:
		return "unsupported_or_invalid_file"
	}
}

// 子进程只处理私有临时目录中的固定文件，不使用 shell；取消杀死进程，输出与运行时间均受限。
func command(ctx context.Context, name, path string) ([]byte, error) {
	run, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, err := parserCommand(run, name, path)
	if err != nil {
		return nil, err
	}
	var out boundedOutput
	c.Stdout = &out
	c.Stderr = &boundedOutput{}
	err = c.Run()
	if run.Err() != nil {
		return nil, errors.Join(ErrRetry, run.Err())
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, ErrUnavailable
	}
	if out.limit {
		return nil, ErrLimit
	}
	return out.Bytes(), err
}

type boundedOutput struct {
	bytes.Buffer
	limit bool
}

func (b *boundedOutput) Write(v []byte) (int, error) {
	if b.Len()+len(v) > 1<<20 {
		b.limit = true
		return 0, ErrLimit
	}
	return b.Buffer.Write(v)
}

func tempInput(body []byte) (string, func(), error) {
	dir, err := os.MkdirTemp("", "fusion-material-")
	if err != nil {
		return "", func() {}, err
	}
	clean := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, "input")
	root, err := os.OpenRoot(dir)
	if err != nil {
		clean()
		return "", func() {}, err
	}
	err = root.WriteFile("input", body, 0o600)
	_ = root.Close()
	if err != nil {
		clean()
		return "", func() {}, err
	}
	return path, clean, nil
}

func (p Parser) picture(ctx context.Context, body []byte) ([]gc.MaterialSection, bool, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 20_000_000 {
		return nil, false, ErrLimit
	}
	if format == "webp" {
		body, err = webpForOCR(body)
		if err != nil {
			return nil, false, err
		}
	}
	path, clean, err := tempInput(body)
	if err != nil {
		return nil, false, err
	}
	defer clean()
	return p.ocr(ctx, path, "图片 OCR（文字识别，未解释图形）")
}

func (p Parser) ocr(ctx context.Context, path, location string) ([]gc.MaterialSection, bool, error) {
	languages := p.OCRLanguages
	if languages == "" {
		languages = "chi_sim+eng"
	}
	tool := "tesseract"
	if languages == "eng" {
		tool = "tesseract-eng"
	} else if languages != "chi_sim+eng" {
		return nil, false, ErrUnavailable
	}
	raw, err := command(ctx, tool, path)
	if err != nil {
		return nil, false, err
	}
	parts, _, err := boundedSections([]gc.MaterialSection{{Location: location, Text: strings.TrimSpace(string(raw))}})
	return parts, true, err
}

func boundedSections(parts []gc.MaterialSection) ([]gc.MaterialSection, bool, error) {
	var out []gc.MaterialSection
	used := 0
	for _, part := range parts {
		if strings.TrimSpace(part.Text) == "" {
			continue
		}
		cost := len(part.Text) + len(part.Location) + 128
		if used+cost > MaxTextBytes {
			return out, true, nil
		}
		used += cost
		out = append(out, part)
	}
	return out, false, nil
}

func paragraphs(text, kind string) []gc.MaterialSection {
	var out []gc.MaterialSection
	for v := range strings.SplitSeq(text, "\n") {
		if strings.TrimSpace(v) != "" {
			out = append(out, gc.MaterialSection{Location: fmt.Sprintf("%s %d", kind, len(out)+1), Text: v})
		}
	}
	return out
}

// 所有命令、选项和文件名均为固定字面量。材料只写入随机 0700 目录中的 input，
// 子进程通过 Dir 读取它；上传者文件名、资源 key 和模型文本都不能成为命令参数。
func parserCommand(ctx context.Context, name, path string) (*exec.Cmd, error) {
	if !filepath.IsAbs(path) {
		return nil, ErrInvalid
	}
	var c *exec.Cmd
	switch name {
	case "pdfinfo":
		c = exec.CommandContext(ctx, "pdfinfo", "input")
	case "pdftotext":
		c = exec.CommandContext(ctx, "pdftotext", "-f", "1", "-l", "40", "-layout", "input", "-")
	case "pdftoppm":
		c = exec.CommandContext(ctx, "pdftoppm", "-f", "1", "-l", "5", "-scale-to", "1600", "-png", "input", "page")
	case "tesseract":
		c = exec.CommandContext(ctx, "tesseract", "input", "stdout", "-l", "chi_sim+eng", "--psm", "3")
	case "tesseract-eng":
		c = exec.CommandContext(ctx, "tesseract", "input", "stdout", "-l", "eng", "--psm", "3")
	case "antiword":
		c = exec.CommandContext(ctx, "antiword", "-m", "UTF-8.txt", "input")
	case "xls2csv":
		c = exec.CommandContext(ctx, "xls2csv", "-s", "utf-8", "-d", "utf-8", "input")
	default:
		return nil, ErrUnavailable
	}
	c.Dir = filepath.Dir(path)
	return c, nil
}

func webpForOCR(body []byte) ([]byte, error) {
	im, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, ErrInvalid
	}
	var out bytes.Buffer
	if err = png.Encode(&out, im); err != nil {
		return nil, err
	}
	if out.Len() > MaxFileBytes {
		return nil, ErrLimit
	}
	return out.Bytes(), nil
}
