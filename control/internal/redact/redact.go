// Package redact strips secrets from URLs and error texts.
package redact

import (
	"net/url"
	"strings"
)

// URL is scheme://host:port, without credentials, path or query.
func URL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "hidden"
	}
	return u.Scheme + "://" + u.Host
}

// Error is an error text with the URL and its secrets removed.
func Error(err error, rawURL string, headers map[string]string) string {
	s := strings.ReplaceAll(err.Error(), rawURL, URL(rawURL))
	secrets := []string{}
	if u, perr := url.Parse(rawURL); perr == nil {
		if u.User != nil {
			if p, ok := u.User.Password(); ok {
				secrets = append(secrets, p, url.QueryEscape(p))
			} else {
				secrets = append(secrets, u.User.Username()) // a bare token
			}
		}
		if len(u.Path) > 8 {
			secrets = append(secrets, u.Path, u.EscapedPath())
		}
		if u.RawQuery != "" {
			secrets = append(secrets, u.RawQuery)
		}
	}
	for _, v := range headers {
		secrets = append(secrets, v)
	}
	for _, v := range secrets {
		if len(v) > 2 {
			s = strings.ReplaceAll(s, v, "***")
		}
	}
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "")
	}
	return s
}
