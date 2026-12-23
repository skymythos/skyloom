package runnerv1

// ProjectPreviewPathV1 表示 Runner 支持明确的预览路径映射；旧 Runner 不接收新增登记字段。
const ProjectPreviewPathV1 = "projectPreviewPathV1"

type ProjectPreviewPathMode string

const (
	ProjectPreviewStripBase    ProjectPreviewPathMode = "strip-base"
	ProjectPreviewPreserveBase ProjectPreviewPathMode = "preserve-base"
)

// ProjectPreviewRegistration 将已授权端口及路径映射交给 Runner；空 PathMode 保持旧 strip 行为。
type ProjectPreviewRegistration struct {
	Port     int                    `json:"port"`
	PathMode ProjectPreviewPathMode `json:"pathMode,omitempty"`
	BasePath string                 `json:"basePath,omitempty"`
}

// AllowedProjectPreviewPort 统一两层代理的端口边界，不允许转发平台内部服务。
func AllowedProjectPreviewPort(port int) bool {
	return port >= 1024 && port <= 65535 && port != 8081 && port != 8082 && port != 9090 && port != 17681
}
