package main

import (
	"context"
	"net/http"
	"testing"
)

func callScriptTool(t *testing.T, app *App, caller rpcCaller, name string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	text, isError := callTool(t, app, withCaller(context.Background(), caller), name, args)
	return decode(t, text), isError
}

func ownerCookie(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == ownerCookieName {
			return c
		}
	}
	return nil
}
