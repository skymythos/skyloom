package agentsservice

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strconv"
	"time"
)

// signedLarkMessage 按飞书自定义机器人协议签名，每次重试使用新时间戳；签名不进入队列。
func signedLarkMessage(payload []byte, secret string) ([]byte, error) {
	var message map[string]any
	if err := json.Unmarshal(payload, &message); err != nil {
		return nil, err
	}
	if message == nil {
		return nil, ErrInvalid
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(timestamp+"\n"+secret))
	message["timestamp"], message["sign"] = timestamp, base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return json.Marshal(message)
}

// signedDingTalkWebhookURL 按钉钉自定义机器人加签协议在目标 URL 追加毫秒时间戳与签名。
func signedDingTalkWebhookURL(rawURL, secret string, now time.Time) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return "", ErrInvalid
	}
	timestamp := strconv.FormatInt(now.UnixMilli(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "\n" + secret))
	q := parsed.Query()
	q.Set("timestamp", timestamp)
	q.Set("sign", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	parsed.RawQuery = q.Encode()
	return parsed.String(), nil
}
