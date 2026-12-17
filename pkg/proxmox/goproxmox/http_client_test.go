/*
Copyright 2026 IONOS Cloud.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package goproxmox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/luthermonson/go-proxmox"
	"github.com/stretchr/testify/require"
)

// A request Proxmox accepts and never answers ends with a timeout error once
// RequestTimeout passes, so the reconcile that sent it fails and is retried
// instead of holding its worker.
func TestNewHTTPClient_ARequestProxmoxNeverAnswersTimesOut(t *testing.T) {
	arrived := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case arrived <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	was := RequestTimeout
	RequestTimeout = 100 * time.Millisecond
	t.Cleanup(func() { RequestTimeout = was })

	done := make(chan error, 1)
	go func() {
		_, err := NewAPIClient(context.Background(), logr.Discard(), server.URL,
			proxmox.WithHTTPClient(NewHTTPClient(http.DefaultTransport)))
		done <- err
	}()

	select {
	case err := <-done:
		select {
		case <-arrived:
		default:
			t.Fatal("the request never reached the server")
		}
		var timeout interface{ Timeout() bool }
		require.ErrorAs(t, err, &timeout)
		require.True(t, timeout.Timeout(), "want a timeout error, got %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("a request Proxmox never answers is still waiting: it is not bounded")
	}
}

// An answer whose body the time limit cuts off reads as no answer, as one
// that never came does: a delete then leaves the VM's images to a later pass
// instead of taking the cut for PVE's refusal.
func TestNewHTTPClient_AnAnswerCutOffByTheLimitIsNoAnswer(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{"version":`))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	was := RequestTimeout
	RequestTimeout = 100 * time.Millisecond
	t.Cleanup(func() { RequestTimeout = was })

	done := make(chan error, 1)
	go func() {
		_, err := NewAPIClient(context.Background(), logr.Discard(), server.URL,
			proxmox.WithHTTPClient(NewHTTPClient(http.DefaultTransport)))
		done <- err
	}()

	select {
	case err := <-done:
		require.Error(t, err)
		require.True(t, gotNoAnswer(err), "a body cut off by the limit must read as no answer, got %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("a stalled body is still being read: it is not bounded")
	}
}

func TestNewHTTPClient_ZeroSetsNoBound(t *testing.T) {
	was := RequestTimeout
	RequestTimeout = 0
	t.Cleanup(func() { RequestTimeout = was })

	require.Zero(t, NewHTTPClient(http.DefaultTransport).Timeout)
}
