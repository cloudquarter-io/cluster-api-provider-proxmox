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
	"net/http"
	"time"
)

// RequestTimeout bounds each request a client from NewHTTPClient sends to
// Proxmox, from its start until its answer is read; 0 sets no bound. The
// manager sets it from --proxmox-request-timeout. Without a bound, a request
// Proxmox accepts and never answers holds the reconcile that sent it, and its
// controller worker, until the connection breaks.
var RequestTimeout = 2 * time.Minute

// NewHTTPClient returns the HTTP client of a Proxmox API client: transport tr,
// each request bounded by RequestTimeout.
func NewHTTPClient(tr http.RoundTripper) *http.Client {
	return &http.Client{Transport: tr, Timeout: RequestTimeout}
}
