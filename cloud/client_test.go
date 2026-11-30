package cloud_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joshyorko/rcc/cloud"
	"github.com/joshyorko/rcc/hamlet"
)

func assertDownloadFailurePreservesDestination(t *testing.T, handler http.HandlerFunc) {
	t.Helper()

	server := httptest.NewServer(handler)
	defer server.Close()

	directory := t.TempDir()
	destination := filepath.Join(directory, "download.bin")
	original := []byte("original content")
	if err := os.WriteFile(destination, original, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := cloud.Download(server.URL, destination); err == nil {
		t.Fatal("download unexpectedly succeeded")
	}
	content, err := os.ReadFile(destination)
	if err != nil {
		t.Fatalf("existing destination was removed: %v", err)
	}
	if string(content) != string(original) {
		t.Fatalf("existing destination was replaced with %q", content)
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(destination) {
		t.Fatalf("download left temporary files behind: %v", entries)
	}
}

func TestDownloadTimeoutCoversStalledBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	dir := t.TempDir()
	err := cloud.DownloadWithTimeout(server.URL, filepath.Join(dir, "archive"), 150*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled transfer: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial archive after timeout: %v, %v", entries, err)
	}
}

func TestDownloadLimitPreservesDestination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("12345"))
	}))
	defer server.Close()
	dir := t.TempDir()
	dest := filepath.Join(dir, "archive")
	if err := os.WriteFile(dest, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cloud.DownloadWithLimit(server.URL, dest, time.Second, 4); err == nil {
		t.Fatal("expected size limit error")
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "original" {
		t.Fatalf("destination: %q, %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files: %v, %v", entries, err)
	}
}

func TestDownloadPreservesExistingDestinationOnHTTPError(t *testing.T) {
	assertDownloadFailurePreservesDestination(t, func(response http.ResponseWriter, request *http.Request) {
		http.Error(response, "failed", http.StatusInternalServerError)
	})
}

func TestDownloadPreservesExistingDestinationOnInterruptedBody(t *testing.T) {
	assertDownloadFailurePreservesDestination(t, func(response http.ResponseWriter, request *http.Request) {
		connection, buffer, err := response.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijacking response: %v", err)
			return
		}
		defer func() {
			if err := connection.Close(); err != nil {
				t.Errorf("closing hijacked connection: %v", err)
			}
		}()
		if _, err := fmt.Fprint(buffer, "HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\npartial"); err != nil {
			t.Errorf("writing interrupted response: %v", err)
			return
		}
		if err := buffer.Flush(); err != nil {
			t.Errorf("flushing interrupted response: %v", err)
		}
	})
}

func TestCannotCreateClientForBadEndpoint(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut, err := cloud.NewClient("http://some.server.com/endpoint")
	must_be.Nil(sut)
	wont_be.Nil(err)
	must_be.True(strings.HasPrefix(err.Error(), "Endpoint '"))

	sut, err = cloud.NewClient("some.server.com/endpoint")
	must_be.Nil(sut)
	wont_be.Nil(err)
	must_be.True(strings.HasPrefix(err.Error(), "Endpoint '"))
}

func TestCanCreateClient(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut, err := cloud.NewClient("https://some.server.com/endpoint")
	wont_be.Nil(sut)
	must_be.Nil(err)
}

func TestCanEnsureHttps(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	_, err := cloud.EnsureHttps("http://some.server.com/endpoint")
	wont_be.Nil(err)

	incoming := "https://some.server.com/endpoint"
	output, err := cloud.EnsureHttps(incoming)
	must_be.Nil(err)
	must_be.Equal(incoming, output)

	special := "http://127.0.0.1:8192/endpoint"
	output, err = cloud.EnsureHttps(special)
	must_be.Nil(err)
	must_be.Equal(special, output)
}
