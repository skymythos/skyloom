package integrations

import "testing"

func TestResolveS3UsePathStyle(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		explicit string
		endpoint string
		want     bool
	}{
		{name: "local ministack defaults to path style", endpoint: "fusion-ministack.svc:4566", want: true},
		{name: "http url non-cloud defaults to path style", endpoint: "http://127.0.0.1:9000", want: true},
		{name: "empty endpoint defaults to path style", endpoint: "", want: true},
		{name: "aliyun oss bare host defaults to virtual host", endpoint: "oss-cn-beijing-internal.aliyuncs.com", want: false},
		{name: "aliyun oss https url defaults to virtual host", endpoint: "https://oss-cn-beijing.aliyuncs.com", want: false},
		{name: "aliyun oss uppercase with port defaults to virtual host", endpoint: "HTTPS://OSS-CN-HANGZHOU.ALIYUNCS.COM:443", want: false},
		{name: "aws s3 defaults to virtual host", endpoint: "https://s3.ap-northeast-1.amazonaws.com", want: false},
		{name: "tencent cos https url defaults to virtual host", endpoint: "https://cos.ap-shanghai.myqcloud.com", want: false},
		{name: "tencent cos bare host defaults to virtual host", endpoint: "cos.ap-guangzhou.myqcloud.com", want: false},
		{name: "explicit true overrides tencent cos endpoint", explicit: "true", endpoint: "https://cos.ap-shanghai.myqcloud.com", want: true},
		{name: "explicit true overrides cloud endpoint", explicit: "true", endpoint: "https://oss-cn-beijing.aliyuncs.com", want: true},
		{name: "explicit 1 overrides cloud endpoint", explicit: "1", endpoint: "https://oss-cn-beijing.aliyuncs.com", want: true},
		{name: "explicit false overrides local endpoint", explicit: "false", endpoint: "http://127.0.0.1:9000", want: false},
		{name: "explicit 0 overrides local endpoint", explicit: "0", endpoint: "fusion-ministack.svc:4566", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := ResolveS3UsePathStyle(tc.explicit, tc.endpoint); got != tc.want {
				t.Fatalf("ResolveS3UsePathStyle(%q, %q) = %v, want %v", tc.explicit, tc.endpoint, got, tc.want)
			}
		})
	}
}
