package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/egress"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

const endpoint = "https://api.github.com/repos/qqqqdh/cli/releases/latest"

var digestRE = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

type release struct {
	version, url, digest string
	size                 int64
}

func selectRelease(data []byte) (release, error) {
	m, err := jscompat.Parse(data)
	if err != nil {
		return release{}, err
	}
	tag := m.Get("tag_name").Text()
	version, ok := strings.CutPrefix(tag, "v")
	if !ok || !versionRE.MatchString(version) || m.Get("draft").Truthy() || m.Get("prerelease").Truthy() {
		return release{}, errors.New("공개 정식 릴리스가 필요합니다.")
	}
	name := archiveName(version)
	url := "https://github.com/qqqqdh/cli/releases/download/" + tag + "/" + name
	for _, asset := range m.Get("assets").Items() {
		if asset.Get("name").Text() != name {
			continue
		}
		size, number := asset.Get("size").Num()
		digest := asset.Get("digest").Text()
		if asset.Get("browser_download_url").Text() != url || !digestRE.MatchString(digest) || !number || size < 1 || size > maxArchive || size != math.Trunc(size) {
			break
		}
		return release{version, url, strings.TrimPrefix(digest, "sha256:"), int64(size)}, nil
	}
	return release{}, errors.New("공식 배포 파일 또는 GitHub SHA-256 확인 실패")
}

var (
	errOrigin   = errors.New("배포 출처 불일치")
	errRedirect = errors.New("리디렉션 횟수 초과")
)

func redirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 4 {
		return errRedirect
	}
	u := req.URL
	if u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" {
		return errOrigin
	}
	switch strings.ToLower(u.Hostname()) {
	case "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github.com":
		req.Header.Del("Referer")
		return nil
	default:
		return errOrigin
	}
}

func download(ctx context.Context, c *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// Only the host is recorded: signed asset URLs can carry credentials.
	if err := egress.Check("업데이트 다운로드", req.URL.Host); err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Ollacode-updater")
	res, err := c.Do(req)
	if err != nil {
		// Signed asset redirect URLs can contain credentials. Never print them.
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded, errOrigin, errRedirect} {
			if errors.Is(err, cause) {
				return nil, cause
			}
		}
		return nil, errors.New("GitHub 다운로드 실패")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("GitHub HTTP %d", res.StatusCode)
	}
	return limited(res.Body, limit)
}

// DownloadNative fetches a pinned release. The installer must call VerifyNative
// on the returned bytes before persisting or executing them.
func DownloadNative(ctx context.Context, version, current, key string, limit int64) (manifest, sig, binary []byte, err error) {
	ok, err := newer(version, current)
	if err != nil {
		return nil, nil, nil, err
	}
	if !ok {
		return nil, nil, nil, errors.New("상위 버전 필요")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{CheckRedirect: redirect}
	base := "https://github.com/qqqqdh/cli/releases/download/v" + version + "/ollacode-" + runtime.GOOS + "-" + runtime.GOARCH
	manifest, err = download(ctx, client, base+".json", 64<<10)
	if err != nil {
		return nil, nil, nil, err
	}
	sig, err = download(ctx, client, base+".sig", 4096)
	if err != nil {
		return nil, nil, nil, err
	}
	if err = verifySignature(manifest, key, string(sig)); err != nil {
		return nil, nil, nil, err
	}
	m, err := jscompat.Parse(manifest)
	if err != nil || m.Get("version").Text() != version || m.Get("os").Text() != runtime.GOOS || m.Get("arch").Text() != runtime.GOARCH {
		return nil, nil, nil, errors.New("배포 버전 또는 대상 불일치")
	}
	if runtime.GOOS == "windows" {
		base += ".exe"
	}
	binary, err = download(ctx, client, base, limit)
	return
}

func github(ctx context.Context, tr http.RoundTripper, current, key string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	client := &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: redirect}
	data, err := download(ctx, client, endpoint, maxJSON)
	if err != nil {
		return "", err
	}
	r, err := selectRelease(data)
	if err != nil {
		return "", err
	}
	if ok, err := newer(r.version, current); !ok {
		return "", err
	}
	b, err := download(ctx, client, r.url, r.size)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	if int64(len(b)) != r.size || !matches(sum[:], r.digest) {
		return "", errors.New("다운로드 무결성 검사 실패")
	}
	sig, err := download(ctx, client, r.url+".sig", 1024)
	if err != nil {
		return "", err
	}
	if err := verifySignature(b, key, strings.TrimSpace(string(sig))); err != nil {
		return "", err
	}
	return r.version, nil
}
