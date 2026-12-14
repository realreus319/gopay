package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gopay/src/config"
)

// WxOAuth 负责收银台在微信内置浏览器里的公众号静默授权，用来自取 OpenID（snsapi_base，无弹窗）。
// 这样外部业务应用无需提供 OpenID，也无需接入微信；OpenID 的获取完全由 GoPay 收银台完成。
type WxOAuth struct {
	client *http.Client
}

// NewWxOAuth 创建授权客户端。
func NewWxOAuth() *WxOAuth {
	return &WxOAuth{client: &http.Client{Timeout: 10 * time.Second}}
}

// Enabled 判断收银台公众号授权是否已配置（appid + secret 均非空）。
func (w *WxOAuth) Enabled() bool {
	return w.getConfig("wx_oauth_appid") != "" && w.getConfig("wx_oauth_secret") != ""
}

func (w *WxOAuth) getConfig(key string) string {
	return strings.TrimSpace(config.Get(key))
}

// AuthorizeURL 构造公众号网页授权地址。redirectURI 必须是已备案并加入「网页授权域名」的回调地址。
func (w *WxOAuth) AuthorizeURL(redirectURI, state string) (string, error) {
	appid := w.getConfig("wx_oauth_appid")
	if appid == "" {
		return "", errors.New("未配置收银台公众号 AppID（wx_oauth_appid）")
	}
	scope := w.getConfig("wx_oauth_scope")
	if scope == "" {
		scope = "snsapi_base"
	}
	base := w.getConfig("wx_oauth_auth_base")
	if base == "" {
		base = "https://open.weixin.qq.com/connect/oauth2/authorize"
	}
	q := url.Values{
		"appid":         {appid},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"scope":         {scope},
		"state":         {state},
	}
	// 微信要求#wechat_redirect 结尾，且不能被 url.QueryEscape 处理掉。
	return base + "?" + q.Encode() + "#wechat_redirect", nil
}

// oauthAccessToken 是公众号换取 access_token 的响应（仅取需要的字段）。
type oauthAccessToken struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	OpenID       string `json:"openid"`
	Scope        string `json:"scope"`
	ErrCode      int    `json:"errcode"`
	ErrMsg       string `json:"errmsg"`
}

// ExchangeOpenID 用授权 code 换取 OpenID。只返回 openid，不落库、不记录 access_token。
func (w *WxOAuth) ExchangeOpenID(code string) (string, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return "", errors.New("缺少微信授权 code")
	}
	appid := w.getConfig("wx_oauth_appid")
	secret := w.getConfig("wx_oauth_secret")
	if appid == "" || secret == "" {
		return "", errors.New("未配置收银台公众号 AppID/Secret")
	}
	tokenURL := w.getConfig("wx_oauth_token_url")
	if tokenURL == "" {
		tokenURL = "https://api.weixin.qq.com/sns/oauth2/access_token"
	}
	q := url.Values{
		"appid":      {appid},
		"secret":     {secret},
		"code":       {code},
		"grant_type": {"authorization_code"},
	}
	resp, err := w.client.Get(tokenURL + "?" + q.Encode())
	if err != nil {
		return "", fmt.Errorf("请求微信授权接口失败：%v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	var at oauthAccessToken
	if err := json.Unmarshal(body, &at); err != nil {
		return "", fmt.Errorf("解析微信授权响应失败：%v", err)
	}
	if at.ErrCode != 0 {
		return "", fmt.Errorf("微信授权失败：%d %s", at.ErrCode, at.ErrMsg)
	}
	if strings.TrimSpace(at.OpenID) == "" {
		return "", errors.New("微信授权未返回 openid")
	}
	return at.OpenID, nil
}
