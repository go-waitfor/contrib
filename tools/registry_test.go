package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/registry"
	oci "github.com/opencontainers/image-spec/specs-go/v1"
)

// The fake registry answers for ghcr.io only, with a certificate from a CA
// generated for this test. Clients reach it either in process or through a
// loopback CONNECT tunnel named by the standard proxy variables. Any request
// that escaped to the real host would fail TLS verification first.
type fakeRegistry struct {
	inner          http.Handler
	server, proxy  *httptest.Server
	pool           *x509.CertPool
	caFile, secret string

	mu        sync.Mutex
	exchanges []exchange
	faults    []*fault
	tokens    map[string]string
	tunnels   []string
}

type exchange struct {
	Method, Path string
	Status       int
	Dropped      bool
}

// A fault applies once to the first request with this method and path prefix.
// Its follow-up, if any, is armed only after it fires.
type fault struct {
	method, path, action string
	next                 *fault
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	t.Helper()
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	f := &fakeRegistry{
		inner:  registry.New(registry.Logger(log.New(io.Discard, "", 0))),
		secret: fmt.Sprintf("fixture-secret-%x", secret),
		tokens: map[string]string{},
		pool:   x509.NewCertPool(),
	}
	caPEM, cert := testCertificates(t)
	f.pool.AppendCertsFromPEM(caPEM)
	f.caFile = filepath.Join(t.TempDir(), "ca.pem")
	write(t, f.caFile, string(caPEM))
	f.server = httptest.NewUnstartedServer(f)
	f.server.Config.ErrorLog = log.New(io.Discard, "", 0)
	f.server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	f.server.StartTLS()
	t.Cleanup(f.server.Close)
	f.proxy = httptest.NewServer(http.HandlerFunc(f.tunnel))
	t.Cleanup(f.proxy.Close)
	return f
}

func testCertificates(t *testing.T) ([]byte, tls.Certificate) {
	t.Helper()
	now := time.Now()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "waitfor fixture CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "ghcr.io"}, DNSNames: []string{"ghcr.io"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}
}

// transport dials the fake for ghcr.io:443 and verifies it with the test CA.
func (f *fakeRegistry) transport() http.RoundTripper {
	addr := f.server.Listener.Addr().String()
	return &http.Transport{
		DialContext: func(ctx context.Context, network, target string) (net.Conn, error) {
			if target != "ghcr.io:443" {
				return nil, fmt.Errorf("unexpected dial %s", target)
			}
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{RootCAs: f.pool},
	}
}

func (f *fakeRegistry) tunnel(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.tunnels = append(f.tunnels, r.Method+" "+r.Host)
	f.mu.Unlock()
	if r.Method != http.MethodConnect || r.Host != "ghcr.io:443" {
		http.Error(w, "the fixture tunnel only reaches ghcr.io:443", http.StatusForbidden)
		return
	}
	dst, err := net.Dial("tcp", f.server.Listener.Addr().String())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	conn, rw, err := w.(http.Hijacker).Hijack()
	if err != nil {
		_ = dst.Close()
		return
	}
	if _, err := conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n")); err != nil {
		_ = conn.Close()
		_ = dst.Close()
		return
	}
	go func() {
		_, _ = io.Copy(dst, rw)
		_ = dst.Close()
	}()
	go func() {
		_, _ = io.Copy(conn, dst)
		_ = conn.Close()
	}()
}

func (f *fakeRegistry) record(r *http.Request, status int, dropped bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.exchanges = append(f.exchanges, exchange{r.Method, r.URL.Path, status, dropped})
}

func registryError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"errors":[{"code":%q,"message":"fixture %s"}]}`, code, strings.ToLower(code))
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (f *fakeRegistry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != "ghcr.io" {
		f.record(r, http.StatusMisdirectedRequest, false)
		http.Error(w, "unexpected host", http.StatusMisdirectedRequest)
		return
	}
	if r.URL.Path == "/token" {
		f.token(w, r)
		return
	}
	repo := ""
	if r.URL.Path != "/v2/" {
		rest := strings.TrimPrefix(r.URL.Path, "/v2/")
		for _, part := range []string{"/manifests/", "/blobs/", "/tags/"} {
			if i := strings.Index(rest, part); i > 0 {
				repo = rest[:i]
				break
			}
		}
		if repo == "" {
			f.record(r, http.StatusNotFound, false)
			registryError(w, http.StatusNotFound, "NAME_INVALID")
			return
		}
	}
	if !f.authorized(r, repo) {
		f.record(r, http.StatusUnauthorized, false)
		challenge := `Bearer realm="https://ghcr.io/token",service="ghcr.io"`
		if repo != "" {
			challenge += fmt.Sprintf(`,scope="repository:%s:pull"`, repo)
		}
		w.Header().Set("WWW-Authenticate", challenge)
		registryError(w, http.StatusUnauthorized, "UNAUTHORIZED")
		return
	}
	if repo == "" {
		f.record(r, http.StatusOK, false)
		return
	}
	switch f.take(r) {
	case "deny":
		f.record(r, http.StatusForbidden, false)
		registryError(w, http.StatusForbidden, "DENIED")
	case "bare404":
		f.record(r, http.StatusNotFound, false)
		w.WriteHeader(http.StatusNotFound)
	case "unavailable":
		f.record(r, http.StatusServiceUnavailable, false)
		registryError(w, http.StatusServiceUnavailable, "UNAVAILABLE")
	case "interrupt": // nothing reaches the registry
		f.record(r, 0, true)
		hangUp(w)
	case "lose": // the registry commits, the client never hears about it
		rec := httptest.NewRecorder()
		f.forward(rec, r, repo)
		f.record(r, rec.Code, true)
		hangUp(w)
	default:
		sw := &statusWriter{ResponseWriter: w}
		f.forward(sw, r, repo)
		f.record(r, sw.status, false)
	}
}

func hangUp(w http.ResponseWriter) {
	if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
		_ = conn.Close()
	}
}

func (f *fakeRegistry) take(r *http.Request) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, ft := range f.faults {
		if ft.method == r.Method && strings.HasPrefix(r.URL.Path, ft.path) {
			f.faults = slices.Delete(f.faults, i, i+1)
			if ft.next != nil {
				f.faults = append(f.faults, ft.next)
			}
			return ft.action
		}
	}
	return ""
}

func (f *fakeRegistry) inject(faults ...*fault) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults = append(f.faults, faults...)
}

// Refuse an image manifest whose blobs are absent, as the OCI spec permits,
// so the tests prove dependency order.
func (f *fakeRegistry) forward(w http.ResponseWriter, r *http.Request, repo string) {
	if r.Method == http.MethodPut && r.Header.Get("Content-Type") == oci.MediaTypeImageManifest {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			registryError(w, http.StatusBadRequest, "MANIFEST_INVALID")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var m oci.Manifest
		if err := json.Unmarshal(body, &m); err != nil {
			registryError(w, http.StatusBadRequest, "MANIFEST_INVALID")
			return
		}
		for _, d := range append([]oci.Descriptor{m.Config}, m.Layers...) {
			if status, _, _ := f.direct(http.MethodHead, "/v2/"+repo+"/blobs/"+d.Digest.String(), "", nil); status != http.StatusOK {
				registryError(w, http.StatusBadRequest, "MANIFEST_BLOB_UNKNOWN")
				return
			}
		}
	}
	f.inner.ServeHTTP(w, r)
}

func (f *fakeRegistry) token(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	if !ok || user != "fixture" || pass != f.secret {
		f.record(r, http.StatusUnauthorized, false)
		registryError(w, http.StatusUnauthorized, "UNAUTHORIZED")
		return
	}
	repo := ""
	for _, scope := range r.URL.Query()["scope"] {
		if parts := strings.Split(scope, ":"); len(parts) == 3 && parts[0] == "repository" {
			repo = parts[1]
		}
	}
	f.mu.Lock()
	token := fmt.Sprintf("fixture-token-%d", len(f.tokens))
	f.tokens[token] = repo
	f.mu.Unlock()
	f.record(r, http.StatusOK, false)
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"token":%q}`, token)
}

func (f *fakeRegistry) authorized(r *http.Request, repo string) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.mu.Lock()
	defer f.mu.Unlock()
	scope, known := f.tokens[token]
	return ok && known && (repo == "" || scope == repo)
}

// direct reads or seeds the inner registry without the client-facing layer.
func (f *fakeRegistry) direct(method, path, media string, body []byte) (int, []byte, string) {
	req := httptest.NewRequest(method, "https://ghcr.io"+path, bytes.NewReader(body))
	req.Header.Set("Accept", strings.Join([]string{oci.MediaTypeImageIndex, oci.MediaTypeImageManifest}, ","))
	if media != "" {
		req.Header.Set("Content-Type", media)
	}
	rec := httptest.NewRecorder()
	f.inner.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes(), rec.Header().Get("Content-Type")
}

func (f *fakeRegistry) seed(t *testing.T, path, media string, body []byte) {
	t.Helper()
	if status, data, _ := f.direct(http.MethodPut, path, media, body); status != http.StatusCreated {
		t.Fatalf("seed %s: %d %s", path, status, data)
	}
}

func (f *fakeRegistry) log() []exchange {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.exchanges)
}

// writes lists every attempted mutation of repository content, failed or not.
func writes(log []exchange) []exchange {
	var all []exchange
	for _, e := range log {
		if e.Method != http.MethodGet && e.Method != http.MethodHead && strings.HasPrefix(e.Path, "/v2/") {
			all = append(all, e)
		}
	}
	return all
}

// tagPuts counts manifest writes by tag, and those the registry accepted.
func tagPuts(log []exchange, tag string) (attempts, accepted map[string]int) {
	attempts, accepted = map[string]int{}, map[string]int{}
	for _, e := range log {
		repo, ref, ok := strings.Cut(strings.TrimPrefix(e.Path, "/v2/"), "/manifests/")
		if e.Method != http.MethodPut || !ok || ref != tag {
			continue
		}
		attempts[repo]++
		if e.Status == http.StatusCreated {
			accepted[repo]++
		}
	}
	return attempts, accepted
}

type fixtureKeychain struct{ secret string }

func (k fixtureKeychain) Resolve(authn.Resource) (authn.Authenticator, error) {
	if k.secret == "" {
		return authn.Anonymous, nil
	}
	return authn.FromConfig(authn.AuthConfig{Username: "fixture", Password: k.secret}), nil
}

func TestImageReference(t *testing.T) {
	tag, err := imageReference("fs", "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, tag.String(), "ghcr.io/go-waitfor/waitfor-fs:v1.0.0")
	equal(t, tag.Context().Scope("push"), "repository:go-waitfor/waitfor-fs:push")
	for _, tc := range [][2]string{
		{"Fs", "v1.0.0"}, {"fs_", "v1.0.0"}, {"a..b", "v1.0.0"}, {"fs/x", "v1.0.0"}, {"", "v1.0.0"},
		{"fs", ""}, {"fs", ".v1"}, {"fs", "v1.0.0+meta"}, {"fs", strings.Repeat("v", 129)}, {"fs", "v1@sha256"},
	} {
		if tag, err := imageReference(tc[0], tc[1]); err == nil {
			t.Errorf("accepted %q %q as %s", tc[0], tc[1], tag)
		}
	}
}

// Build the expected images of a synthetic set without any build or layout.
func syntheticImages(t *testing.T, dirs ...string) []memberImage {
	t.Helper()
	b := batch{release: release{dirs, "v1.2.3", strings.Repeat("a", 40)}, out: t.TempDir()}
	var images []memberImage
	for _, dir := range dirs {
		archives := map[target][]byte{}
		for _, arch := range []string{"amd64", "arm64"} {
			tg := target{"linux", arch}
			name, _ := tg.names(dir, b.version)
			path := filepath.Join(b.out, name)
			if err := writeArchive(path, []entry{{"waitfor-" + dir, 0755, []byte(dir + arch)}, {"LICENSE", 0644, []byte("license")}}); err != nil {
				t.Fatal(err)
			}
			archives[tg] = []byte(read(t, path))
		}
		img, err := b.expectedImage(dir, archives)
		if err != nil {
			t.Fatal(err)
		}
		images = append(images, img)
	}
	return images
}

// Resolve every tag and digest without the publisher's client.
func readBack(t *testing.T, f *fakeRegistry, images []memberImage) {
	t.Helper()
	for _, img := range images {
		repo := "/v2/" + img.tag.RepositoryStr()
		for _, ref := range []string{img.tag.TagStr(), img.index.digest.String()} {
			status, data, media := f.direct(http.MethodGet, repo+"/manifests/"+ref, "", nil)
			if status != http.StatusOK || media != oci.MediaTypeImageIndex || !bytes.Equal(data, img.index.data) {
				t.Fatalf("%s:%s: %d %s", repo, ref, status, media)
			}
		}
		for _, p := range img.platforms {
			status, data, _ := f.direct(http.MethodGet, repo+"/manifests/"+p.manifest.digest.String(), "", nil)
			if status != http.StatusOK || !bytes.Equal(data, p.manifest.data) {
				t.Fatalf("%s %s manifest: %d", repo, p.platform, status)
			}
			for _, b := range []blob{p.config, p.layer} {
				status, data, _ := f.direct(http.MethodGet, repo+"/blobs/"+b.digest.String(), "", nil)
				if status != http.StatusOK || !bytes.Equal(data, b.data) {
					t.Fatalf("%s %s blob %s: %d", repo, p.platform, b.digest, status)
				}
			}
		}
	}
}

func TestRegistryReconcile(t *testing.T) {
	images := syntheticImages(t, "alpha", "bravo", "charlie")
	run := func(t *testing.T, f *fakeRegistry, reason string) (string, string) {
		t.Helper()
		var out, progress bytes.Buffer
		c := registryClient{fixtureKeychain{f.secret}, f.transport(), &progress}
		err := c.reconcile(t.Context(), images, &out)
		if reason == "" && err != nil {
			t.Fatalf("%v\n%s", err, &progress)
		}
		if reason != "" && (err == nil || !strings.Contains(err.Error(), reason) || out.Len() != 0) {
			t.Fatalf("expected %q and no summary, got %v\n%s", reason, err, &out)
		}
		if strings.Contains(out.String()+progress.String(), f.secret) || (err != nil && strings.Contains(err.Error(), f.secret)) {
			t.Fatal("credential in output")
		}
		t.Logf("%d registry writes so far\n%s%v", len(writes(f.log())), &progress, err)
		return out.String(), progress.String()
	}
	tagPath := func(dir string) string { return "/v2/go-waitfor/waitfor-" + dir + "/manifests/v1.2.3" }

	t.Run("publish then read only", func(t *testing.T) {
		f := newFakeRegistry(t)
		first, _ := run(t, f, "")
		var want strings.Builder
		for _, img := range images {
			fmt.Fprintf(&want, "%s published\n  linux/amd64 %s\n  linux/arm64 %s\n", img.pinned(), img.platforms[0].manifest.digest, img.platforms[1].manifest.digest)
		}
		equal(t, first, want.String())
		readBack(t, f, images)
		before := len(f.log())
		second, _ := run(t, f, "")
		equal(t, second, strings.ReplaceAll(first, " published\n", " present\n"))
		if w := writes(f.log()[before:]); len(w) != 0 {
			t.Fatalf("completed batch wrote %v", w)
		}
		_, accepted := tagPuts(f.log(), "v1.2.3")
		equal(t, fmt.Sprint(accepted), "map[go-waitfor/waitfor-alpha:1 go-waitfor/waitfor-bravo:1 go-waitfor/waitfor-charlie:1]")
	})

	for _, tc := range []struct {
		name, reason string
		setup        func(*testing.T, *fakeRegistry)
	}{
		{"conflict", "conflicting content is never replaced", func(t *testing.T, f *fakeRegistry) {
			f.seed(t, tagPath("charlie"), oci.MediaTypeImageIndex, []byte(`{"schemaVersion":2,"mediaType":"`+oci.MediaTypeImageIndex+`","manifests":[]}`))
		}},
		{"incomplete", "is incomplete", func(t *testing.T, f *fakeRegistry) {
			for _, p := range images[2].platforms {
				f.seed(t, "/v2/go-waitfor/waitfor-charlie/manifests/"+p.manifest.digest.String(), oci.MediaTypeImageManifest, p.manifest.data)
			}
			f.seed(t, tagPath("charlie"), oci.MediaTypeImageIndex, images[2].index.data)
		}},
		{"denied", "access denied", func(t *testing.T, f *fakeRegistry) { f.inject(&fault{"GET", tagPath("bravo"), "deny", nil}) }},
		{"bare 404", "inconclusive response", func(t *testing.T, f *fakeRegistry) { f.inject(&fault{"GET", tagPath("charlie"), "bare404", nil}) }},
		{"unavailable", "transient registry failure", func(t *testing.T, f *fakeRegistry) { f.inject(&fault{"GET", tagPath("bravo"), "unavailable", nil}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeRegistry(t)
			tc.setup(t, f)
			_, progress := run(t, f, tc.reason)
			if w := writes(f.log()); len(w) != 0 {
				t.Fatalf("wrote %v", w)
			}
			if !strings.Contains(progress, "waitfor-alpha:v1.2.3 confirmed absent") {
				t.Fatalf("expected the first member to be absent:\n%s", progress)
			}
		})
	}

	t.Run("lost replies and interruption", func(t *testing.T) {
		f := newFakeRegistry(t)
		f.inject(&fault{"PUT", tagPath("alpha"), "lose", nil},
			&fault{"PATCH", "/v2/go-waitfor/waitfor-bravo/blobs/uploads/", "interrupt", nil})
		_, progress := run(t, f, "uncertain write")
		if !strings.Contains(progress, "waitfor-alpha:v1.2.3: write reply failed, read-back confirmed") {
			t.Fatal(progress)
		}
		f.inject(&fault{"PUT", tagPath("bravo"), "lose", &fault{"GET", tagPath("bravo"), "unavailable", nil}})
		run(t, f, "uncertain write of ghcr.io/go-waitfor/waitfor-bravo:v1.2.3")
		third, _ := run(t, f, "")
		before := len(f.log())
		fourth, _ := run(t, f, "")
		if w := writes(f.log()[before:]); len(w) != 0 {
			t.Fatalf("completed batch wrote %v", w)
		}
		equal(t, fourth, strings.ReplaceAll(third, " published\n", " present\n"))
		if !strings.Contains(third, images[2].pinned()+" published") || strings.Count(third, " present\n") != 2 {
			t.Fatal(third)
		}
		readBack(t, f, images)
		attempts, accepted := tagPuts(f.log(), "v1.2.3")
		equal(t, fmt.Sprint(attempts), fmt.Sprint(accepted))
		equal(t, fmt.Sprint(accepted), "map[go-waitfor/waitfor-alpha:1 go-waitfor/waitfor-bravo:1 go-waitfor/waitfor-charlie:1]")
	})

	t.Run("anonymous", func(t *testing.T) {
		f := newFakeRegistry(t)
		c := registryClient{fixtureKeychain{}, f.transport(), io.Discard}
		if err := c.reconcile(t.Context(), images, io.Discard); err == nil || !strings.Contains(err.Error(), "no credentials for ghcr.io") {
			t.Fatal(err)
		}
		if len(f.log()) != 0 {
			t.Fatal(f.log())
		}
	})
}

// The test executable acts as the configured Docker credential helper. It
// records each call and answers only a read for ghcr.io.
func credentialHelper() {
	log.SetFlags(0)
	dir := os.Getenv("FAKE_CREDENTIALS")
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	call := strings.Join(os.Args[1:], " ") + " " + strings.TrimSpace(string(input))
	calls, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := fmt.Fprintln(calls, call); err != nil {
		log.Fatal(err)
	}
	if err := calls.Close(); err != nil {
		log.Fatal(err)
	}
	if call != "get ghcr.io" {
		fmt.Print("credentials not found in native keychain")
		os.Exit(1)
	}
	secret, err := os.ReadFile(filepath.Join(dir, "secret"))
	if err != nil {
		log.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]string{"ServerURL": "ghcr.io", "Username": "fixture", "Secret": string(secret)}); err != nil {
		log.Fatal(err)
	}
}
