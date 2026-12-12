package main

import (
	"os"
	"strings"
)

func httpAddress() string {
	if addr := os.Getenv("HTTP_ADDR"); addr != "" {
		return addr
	}
	return "127.0.0.1:8080"
}

func secureCookie() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("AUTH_COOKIE_SECURE")), "false")
}
