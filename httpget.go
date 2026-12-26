package main

import "net/http"

func newGet(url string) (*http.Request, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err == nil {
		req.Header.Set("User-Agent", "Mozilla/5.0")
	}
	return req, err
}
