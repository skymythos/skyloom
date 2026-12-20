package store

import (
	"encoding/json"

	"github.com/google/uuid"
)

const (
	// DefaultListPageSize 定义存储层单次游标扫描页的默认条数。
	DefaultListPageSize = 32
	// ResponseByteBudget 定义单页返回结果的序列化字节上限，防止响应溢出。
	ResponseByteBudget = (4 << 20) - 4096
)

type pageBuilder[T any] struct {
	ResultPage[T]
	used int
}

// ReadPage 按底层 UUID keyset 游标连续扫描并执行业务过滤，同时遵守条数与 4MB 传输字节预算。
func ReadPage[T any](
	cursor string,
	size int,
	fetch func(string, int) (ResultPage[Document], error),
	project func(Document) (T, bool, error),
) (ResultPage[T], error) {
	result := pageBuilder[T]{ResultPage: ResultPage[T]{Items: []T{}}}
	if size < 1 || size > 100 {
		return result.ResultPage, ErrInvalid
	}
	for {
		page, err := fetch(cursor, min(DefaultListPageSize, size-len(result.Items)))
		if err != nil {
			return ResultPage[T]{}, err
		}
		full, err := result.consume(page, cursor, project)
		if err != nil {
			return ResultPage[T]{}, err
		}
		if full || len(result.Items) == size || result.NextCursor == "" {
			return result.ResultPage, nil
		}
		cursor = result.NextCursor
	}
}

func (p *pageBuilder[T]) consume(
	page ResultPage[Document],
	cursor string,
	project func(Document) (T, bool, error),
) (bool, error) {
	for _, doc := range page.Items {
		value, keep, err := project(doc)
		if err != nil {
			return false, err
		}
		if keep {
			raw, err := json.Marshal(value)
			if err != nil || len(raw) > ResponseByteBudget {
				return false, ErrUnavailable
			}
			if p.used+len(raw)+1 > ResponseByteBudget {
				p.NextCursor = cursor
				return true, nil
			}
			p.used += len(raw) + 1
			p.Items = append(p.Items, value)
		}
		cursor = doc.ID
	}
	p.NextCursor = page.NextCursor
	return false, nil
}

// ValidateUUIDCursor 校验列表查询分页游标与返回列表单调递增关系。
func ValidateUUIDCursor(cursor string, items []Document, next string, size int) error {
	if len(items) > size {
		return ErrUnavailable
	}
	previous := cursor
	for _, item := range items {
		if item.ID <= previous {
			return ErrUnavailable
		}
		previous = item.ID
	}
	if next == "" {
		return nil
	}
	id, err := uuid.Parse(next)
	if err != nil || id.String() != next || next <= cursor || next < previous {
		return ErrUnavailable
	}
	return nil
}
