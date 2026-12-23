package gitconnector

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const remoteCatalogPageSize = 100
const remoteCatalogPageLimit = 1000

// readRemoteCatalog 只向已配置的 API 地址请求连续页，不跟随上游提供的任意 URL。
// 后续页失败或触及保护上限时返回错误，不能将部分目录作为完整结果交给选择器。
func readRemoteCatalog[T any](ctx context.Context, registry *Registry, provider Provider, endpoint, secret string, target *[]T) error {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return ErrRemoteUnavailable
	}
	values := make([]T, 0)
	for page := 1; page <= remoteCatalogPageLimit; page++ {
		query := parsed.Query()
		query.Set("page", strconv.Itoa(page))
		query.Set("per_page", strconv.Itoa(remoteCatalogPageSize))
		parsed.RawQuery = query.Encode()
		var batch []T
		headers, err := registry.getRemotePage(ctx, provider, parsed.String(), secret, &batch)
		if err != nil {
			return err
		}
		values = append(values, batch...)
		more, err := remoteCatalogHasNext(headers, page, len(batch))
		if err != nil {
			return err
		}
		if !more {
			*target = values
			return nil
		}
		if len(batch) == 0 {
			return fmt.Errorf("%w: empty catalog page has a successor", ErrRemoteUnavailable)
		}
	}
	return fmt.Errorf("%w: catalog pagination limit exceeded", ErrRemoteUnavailable)
}

func remoteCatalogHasNext(headers http.Header, page, count int) (bool, error) {
	// GitLab 的显式空 X-Next-Page 表示末页；部分部署不返回该头。
	if next, ok := headers["X-Next-Page"]; ok {
		value := strings.TrimSpace(strings.Join(next, ""))
		if value == "" {
			return false, nil
		}
		number, err := strconv.Atoi(value)
		if err != nil || number != page+1 {
			return false, fmt.Errorf("%w: invalid catalog next page", ErrRemoteUnavailable)
		}
		return true, nil
	}
	if links := headers.Values("Link"); len(links) > 0 {
		for _, link := range links {
			for _, part := range strings.Split(link, ",") {
				fields := strings.Split(part, ";")
				for _, field := range fields[1:] {
					pair := strings.SplitN(strings.TrimSpace(field), "=", 2)
					if len(pair) != 2 || pair[0] != "rel" {
						continue
					}
					for _, relation := range strings.Fields(strings.Trim(pair[1], "\"")) {
						if relation != "next" {
							continue
						}
						next, err := url.Parse(strings.Trim(strings.TrimSpace(fields[0]), "<>"))
						if err != nil {
							return false, ErrRemoteUnavailable
						}
						number, err := strconv.Atoi(next.Query().Get("page"))
						if err != nil || number != page+1 {
							return false, fmt.Errorf("%w: invalid catalog next page", ErrRemoteUnavailable)
						}
						return true, nil
					}
				}
			}
		}
		return false, nil
	}
	// 兼容不返回分页头的代理；以原始记录数判断，不能用校验过滤后的数量。
	return count == remoteCatalogPageSize, nil
}
