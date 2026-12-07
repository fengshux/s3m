package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"s3m/internal/redact"
)

func TestNewClientDebugRedactsHTTPTrace(t *testing.T) {
	const (
		accessKey = "ak-debug-lower-123456"
		secretKey = "SK-DEBUG-TRACE-MUST-NOT-APPEAR"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><ListAllMyBucketsResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Owner><ID>test</ID><DisplayName>test</DisplayName></Owner><Buckets></Buckets></ListAllMyBucketsResult>`)
	}))
	defer server.Close()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	redact.Register(accessKey, secretKey)
	oldWriter := debugTraceWriter
	var logs bytes.Buffer
	debugTraceWriter = redact.NewWriter(&logs)
	t.Cleanup(func() { debugTraceWriter = oldWriter })
	client, err := NewClient(&Config{
		Endpoint:  u.Host,
		AccessKey: accessKey,
		SecretKey: secretKey,
		UseSSL:    false,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListBuckets(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := debugTraceWriter.Flush(); err != nil {
		t.Fatal(err)
	}

	got := logs.String()
	if !strings.Contains(got, "---------START-HTTP---------") || !strings.Contains(got, "GET") {
		t.Fatalf("debug 脱敏后丢失基本诊断信息: %q", got)
	}
	for _, forbidden := range []string{accessKey, secretKey, "Credential=", "Signature=", "SignedHeaders="} {
		if strings.Contains(got, forbidden) {
			t.Errorf("debug trace 仍包含认证材料 %q:\n%s", forbidden, got)
		}
	}
	if !strings.Contains(got, "Authorization: [REDACTED]") {
		t.Errorf("debug Authorization 未被完整脱敏:\n%s", got)
	}
}
