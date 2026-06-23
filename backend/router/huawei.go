package router

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Snapshot struct {
	Timestamp  time.Time
	ConnDomain string
	RxBytes    uint64
	TxBytes    uint64
	RxPackets  uint64
	TxPackets  uint64
}

type Client struct {
	baseURL  string
	username string
	password string
	http     *http.Client
	loggedIn bool
}

func New(baseURL, username, password string, insecure bool) (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: insecure},
	}
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		username: username,
		password: password,
		http:     &http.Client{Transport: tr, Jar: jar, Timeout: 15 * time.Second},
	}, nil
}

// stripBOMAndTrim removes a UTF-8 BOM prefix (Huawei serves GetRandCount.asp
// with one) and trims surrounding whitespace.
func stripBOMAndTrim(b []byte) string {
	const utf8BOM = "\xef\xbb\xbf"
	s := string(b)
	s = strings.TrimPrefix(s, utf8BOM)
	return strings.TrimSpace(s)
}

func (c *Client) Login() error {
	if _, err := c.http.Get(c.baseURL + "/"); err != nil {
		return fmt.Errorf("prime: %w", err)
	}

	req, _ := http.NewRequest(http.MethodPost, c.baseURL+"/asp/GetRandCount.asp", nil)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("token: %w", err)
	}
	rawTok, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	token := stripBOMAndTrim(rawTok)
	if token == "" {
		return errors.New("empty CSRF token")
	}

	// Huawei's JS sets a literal cookie whose NAME contains colons; the browser
	// stores this as-is, and login.cgi looks for it on the next request.
	u, _ := url.Parse(c.baseURL)
	cookieName := "Cookie:UserName:" + c.username + ":Language:english:id"
	c.http.Jar.SetCookies(u, []*http.Cookie{{Name: cookieName, Value: "-1", Path: "/"}})

	form := url.Values{
		"UserName":     {c.username},
		"PassWord":     {base64.StdEncoding.EncodeToString([]byte(c.password))},
		"Language":     {"english"},
		"x.X_HW_Token": {token},
	}
	resp2, err := c.http.PostForm(c.baseURL+"/login.cgi", form)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	body, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	bodyStr := string(body)
	if !strings.Contains(bodyStr, "top.location.replace") || strings.Contains(bodyStr, "/login.asp") {
		return fmt.Errorf("login rejected: %s", truncate(bodyStr, 200))
	}

	if _, err := c.http.Get(c.baseURL + "/index.asp"); err != nil {
		return fmt.Errorf("post-login dashboard: %w", err)
	}
	c.loggedIn = true
	return nil
}

// Matches: new WANStats("domain", "txPkts", "txBytes", "txErrs", "txDisc", "rxPkts", "rxBytes", "rxErrs", "rxDisc")
var wanStatsRx = regexp.MustCompile(`new\s+WANStats\s*\(\s*"([^"]+)"\s*,\s*"(\d+)"\s*,\s*"(\d+)"\s*,\s*"(\d+)"\s*,\s*"(\d+)"\s*,\s*"(\d+)"\s*,\s*"(\d+)"\s*,\s*"(\d+)"\s*,\s*"(\d+)"\s*\)`)

func (c *Client) FetchSnapshot() (*Snapshot, error) {
	if !c.loggedIn {
		if err := c.Login(); err != nil {
			return nil, err
		}
	}
	resp, err := c.http.Get(c.baseURL + "/html/bbsp/waninfo/waninfo.asp")
	if err != nil {
		return nil, fmt.Errorf("fetch waninfo: %w", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	bodyStr := string(body)

	if len(bodyStr) < 5000 && strings.Contains(bodyStr, "login.asp") {
		c.loggedIn = false
		if err := c.Login(); err != nil {
			return nil, err
		}
		resp2, err := c.http.Get(c.baseURL + "/html/bbsp/waninfo/waninfo.asp")
		if err != nil {
			return nil, fmt.Errorf("fetch waninfo (retry): %w", err)
		}
		body, _ = io.ReadAll(resp2.Body)
		resp2.Body.Close()
		bodyStr = string(body)
	}

	matches := wanStatsRx.FindAllStringSubmatch(bodyStr, -1)
	if len(matches) == 0 {
		return nil, errors.New("no WANStats(...) calls found in response")
	}

	// 4 connections are exposed (PPPoE + management/VoIP/IPTV).
	// The active internet connection is whichever has the largest counters.
	var best *Snapshot
	var bestTotal uint64
	for _, m := range matches {
		txPkts, _ := strconv.ParseUint(m[2], 10, 64)
		txBytes, _ := strconv.ParseUint(m[3], 10, 64)
		rxPkts, _ := strconv.ParseUint(m[6], 10, 64)
		rxBytes, _ := strconv.ParseUint(m[7], 10, 64)
		total := txBytes + rxBytes
		if total >= bestTotal {
			bestTotal = total
			best = &Snapshot{
				Timestamp:  time.Now(),
				ConnDomain: m[1],
				RxBytes:    rxBytes,
				TxBytes:    txBytes,
				RxPackets:  rxPkts,
				TxPackets:  txPkts,
			}
		}
	}
	if best == nil || bestTotal == 0 {
		return nil, errors.New("all WAN counters are zero")
	}
	return best, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
