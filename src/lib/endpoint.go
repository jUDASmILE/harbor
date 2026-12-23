// Copyright Project Harbor Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package lib

import (
	"net/url"
	"strings"

	"github.com/goharbor/harbor/src/lib/errors"
)

// NormalizeAndValidateHTTPURL checks whether the provided string is a valid HTTP URL and normalizes it.
// If it is, return the URL in format "scheme://host:port" to avoid the SSRF
func NormalizeAndValidateHTTPURL(s string) (string, error) {
	s = strings.Trim(s, " ")
	s = strings.TrimRight(s, "/")
	if len(s) == 0 {
		return "", errors.New(nil).WithCode(errors.BadRequestCode).WithMessage("empty string")
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", errors.New(nil).WithCode(errors.BadRequestCode).WithMessagef("invalid URL: %s", err.Error())
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New(nil).WithCode(errors.BadRequestCode).WithMessagef("invalid HTTP scheme: %s", u.Scheme)
	}
	// To avoid SSRF security issue, refer to #3755 for more detail
	// Normalize host to lowercase per RFC 1035 (preserving scheme & path casing)
	normalized := url.URL{Scheme: u.Scheme, Host: NormalizeURLHost(u.Host)}
	return normalized.String() + u.Path, nil
}

// NormalizeURLHost folds the host name while preserving a scoped IPv6 address's zone.
func NormalizeURLHost(host string) string {
	if strings.HasPrefix(host, "[") {
		if address, zone, found := strings.Cut(host, "%"); found {
			return strings.ToLower(address) + "%" + zone
		}
	}
	return strings.ToLower(host)
}
