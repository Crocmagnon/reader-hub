package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/firmware"
	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
)

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestConfig_Load(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "/run/credentials/reader-hub.service")
	cfg, err := Load(write(t, `{"listen":"127.0.0.1:8020","state_dir":"/var/lib/reader-hub","users":[{"id":"gaugendre",
		"readeck":{"url":"http://localhost:8006","token_file":"readeck-gaugendre"},
		"libraries":[{"id":"readeck","name":"Readeck","sources":["readeck"],"status":"not_read","sort":[{"field":"added","desc":true}]}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:8020" || cfg.StateDir != "/var/lib/reader-hub" || len(cfg.Users) != 1 {
		t.Fatalf("cfg = %+v", cfg)
	}
	u := cfg.Users[0]
	if u.ID != "gaugendre" || u.Readeck == nil || u.Readeck.URL != "http://localhost:8006" ||
		u.Readeck.TokenFile != "/run/credentials/reader-hub.service/readeck-gaugendre" {
		t.Errorf("user = %+v, readeck = %+v", u, u.Readeck)
	}
	want := hub.Library{ID: "readeck", Name: "Readeck", Sources: []string{"readeck"}, Status: hub.NotRead,
		Sort: []hub.SortKey{{Field: hub.SortAdded, Desc: true}}}
	if len(u.Libraries) != 1 || u.Libraries[0].ID != want.ID || u.Libraries[0].Status != want.Status ||
		len(u.Libraries[0].Sort) != 1 || u.Libraries[0].Sort[0] != want.Sort[0] {
		t.Errorf("libraries = %+v", u.Libraries)
	}
}

func TestConfig_Invalid(t *testing.T) {
	for name, content := range map[string]string{
		"duplicate user":      `{"state_dir":"/s","users":[{"id":"a"},{"id":"a"}]}`,
		"no state_dir":        `{"users":[{"id":"a"}]}`,
		"unknown field":       `{"state_dir":"/s","user":[]}`,
		"miniflux no url":     `{"state_dir":"/s","users":[{"id":"a","miniflux":{"token_file":"t"}}]}`,
		"miniflux no token":   `{"state_dir":"/s","users":[{"id":"a","miniflux":{"url":"http://m"}}]}`,
		"relative public_url": `{"state_dir":"/s","users":[{"id":"a","miniflux":{"url":"http://m","token_file":"t","public_url":"reader"}}]}`,
		"ftp public_url":      `{"state_dir":"/s","users":[{"id":"a","miniflux":{"url":"http://m","token_file":"t","public_url":"ftp://reader"}}]}`,
	} {
		if _, err := Load(write(t, content)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestConfig_Miniflux(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "/creds")
	cfg, err := Load(write(t, `{"state_dir":"/s","users":[
		{"id":"a","miniflux":{"url":"http://localhost:8001","token_file":"miniflux-a","public_url":"https://reader.example/"}},
		{"id":"b","miniflux":{"url":"http://localhost:8001","token_file":"/abs/token"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []Miniflux{
		{URL: "http://localhost:8001", TokenFile: "/creds/miniflux-a", PublicURL: "https://reader.example/"},
		{URL: "http://localhost:8001", TokenFile: "/abs/token"},
	}
	for i, u := range cfg.Users {
		if u.Miniflux == nil || *u.Miniflux != want[i] || u.Readeck != nil {
			t.Errorf("user %s: miniflux = %+v, want %+v", u.ID, u.Miniflux, want[i])
		}
	}
}

func TestConfig_MaxCount(t *testing.T) {
	cfg, err := Load(write(t, `{"state_dir":"/s","users":[{"id":"a","miniflux":{"url":"http://m","token_file":"t"},
		"libraries":[{"id":"flux","sources":["miniflux"],"max_count":50}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Users[0].Libraries[0].Max; got != 50 {
		t.Errorf("max = %d, want 50", got)
	}
}

func TestConfig_LibrariesNotValidated(t *testing.T) {
	cfg, err := Load(write(t, `{"state_dir":"/s","users":[{"id":"a","readeck":{"url":"http://r","token_file":"t"},"libraries":[
		{"id":"x","sources":["readeck"]},
		{"id":"x","sources":["miniflux"],"max_count":-1,"status":"bogus","sort":[{"field":"author"}]}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	libs := cfg.Users[0].Libraries
	if len(libs) != 2 || libs[0].Status != hub.AllStatuses || libs[1].Status != hub.StatusFilter(-1) || libs[1].Sort[0].Field != hub.SortField("author") ||
		libs[1].Max != -1 || libs[1].Sources[0] != "miniflux" {
		t.Errorf("libraries = %+v", libs)
	}
	if got := cfg.Users[0].Sources(); len(got) != 1 || got[0] != "readeck" {
		t.Errorf("sources = %v", got)
	}
}

func TestConfig_Login(t *testing.T) {
	cfg, err := Load(write(t, `{"state_dir":"/s","users":[{"id":"a","login":"alice"},{"id":"b"}]}`))
	if err != nil || cfg.Users[0].Login != "alice" || cfg.Users[1].Login != "" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
	_, err = Load(write(t, `{"state_dir":"/s","users":[{"id":"a","login":"x"},{"id":"b","login":"x"}]}`))
	if err == nil || err.Error() != `login "x" used by users a and b` {
		t.Errorf("err = %v", err)
	}
}

func webJSON(url, deviceURL, clientID, issuer, secret string) string {
	return `{"state_dir":"/s","web":{"url":"` + url + `","device_url":"` + deviceURL + `","oidc":{"issuer":"` + issuer +
		`","client_id":"` + clientID + `","client_secret_file":"` + secret + `"}}}`
}

func TestConfig_Web(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "/creds")
	cfg, err := Load(write(t, webJSON("https://h", "https://d:8443", "id", "https://auth/path", "secret")))
	if err != nil {
		t.Fatal(err)
	}
	want := Web{URL: "https://h", DeviceURL: "https://d:8443", Issuer: "https://auth/path", ClientID: "id",
		ClientSecretFile: "/creds/secret"}
	if cfg.Web == nil || *cfg.Web != want {
		t.Errorf("web = %+v, want %+v", cfg.Web, want)
	}
	cfg, err = Load(write(t, webJSON("https://h", "https://d", "id", "https://auth", "/abs/none")))
	if err != nil || cfg.Web.ClientSecretFile != "/abs/none" {
		t.Errorf("abs: %+v, %v", cfg.Web, err)
	}
	if cfg, err = Load(write(t, `{"state_dir":"/s"}`)); err != nil || cfg.Web != nil {
		t.Errorf("absent: %+v, %v", cfg.Web, err)
	}
	for _, bad := range []string{"https://h/", "https://h/web", "https://h?x=1", "https://h#f", "http://h", "https://"} {
		if _, err := Load(write(t, webJSON(bad, "https://d", "id", "https://auth", "s"))); err == nil {
			t.Errorf("url %q accepted", bad)
		}
		if _, err := Load(write(t, webJSON("https://h", bad, "id", "https://auth", "s"))); err == nil {
			t.Errorf("device_url %q accepted", bad)
		}
	}
	if _, err := Load(write(t, webJSON("https://h", "https://d", "", "https://auth", "s"))); err == nil {
		t.Error("missing client_id accepted")
	}
	if _, err := Load(write(t, webJSON("https://h", "https://d", "id", "http://auth", "s"))); err == nil {
		t.Error("http issuer accepted")
	}
}

func TestConfig_BookOrbit(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "/creds")
	cfg, err := Load(write(t, `{"state_dir":"/s","users":[{"id":"a",
		"readeck":{"url":"http://r","token_file":"t"},
		"bookorbit":{"url":"http://localhost:3000","token_file":"bookorbit-a"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	u := cfg.Users[0]
	if want := (Conn{URL: "http://localhost:3000", TokenFile: "/creds/bookorbit-a"}); u.BookOrbit == nil || *u.BookOrbit != want {
		t.Errorf("bookorbit = %+v, want %+v", u.BookOrbit, want)
	}
	if got := u.Sources(); !slices.Equal(got, []string{"readeck", "bookorbit"}) {
		t.Errorf("sources = %v", got)
	}
	for name, content := range map[string]string{
		"no url":   `{"state_dir":"/s","users":[{"id":"a","bookorbit":{"token_file":"t"}}]}`,
		"no token": `{"state_dir":"/s","users":[{"id":"a","bookorbit":{"url":"http://b"}}]}`,
	} {
		if _, err := Load(write(t, content)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func xteinkSource(t *testing.T) firmware.Source {
	t.Helper()
	src, err := firmware.NewSource("xteink-", "reader-xteink-{version}-{board}.bin")
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func TestConfig_FirmwareLegacy(t *testing.T) {
	cfg, err := Load(write(t, `{"state_dir":"/var/lib/reader-hub","firmware":{"repo":"Crocmagnon/reader-xteink"}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := &Firmware{CacheDir: "/var/lib/reader-hub/firmware", APIURL: "https://api.github.com", Sources: []FirmwareSource{
		{Board: "x4pro", Source: xteinkSource(t), Repo: "Crocmagnon/reader-xteink", MaxSize: 8 << 20},
	}}
	if !reflect.DeepEqual(cfg.Firmware, want) {
		t.Fatalf("firmware = %+v, want %+v", cfg.Firmware, want)
	}
	cfg, err = Load(write(t, `{"state_dir":"/s","firmware":{"repo":"o/r","cache_dir":"/var/cache/fw","api_url":"http://127.0.0.1:9/"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if fw := cfg.Firmware; fw == nil || fw.CacheDir != "/var/cache/fw" || fw.APIURL != "http://127.0.0.1:9/" || fw.Sources[0].Repo != "o/r" {
		t.Fatalf("firmware = %+v", cfg.Firmware)
	}
	for _, content := range []string{`{"state_dir":"/s"}`, `{"state_dir":"/s","firmware":null}`} {
		if cfg, err := Load(write(t, content)); err != nil || cfg.Firmware != nil {
			t.Fatalf("%s: %+v, %v; want no firmware", content, cfg.Firmware, err)
		}
	}
}

func TestConfig_FirmwareSources(t *testing.T) {
	cfg, err := Load(write(t, `{"state_dir":"/s","firmware":{"cache_dir":"/var/cache/fw",
		"x4pro":{"repo":"Crocmagnon/reader-xteink","tag_prefix":"xteink-","asset":"reader-xteink-{version}-{board}.bin"},
		"kobo":{"repo":"Crocmagnon/reader-kobo","tag_prefix":"kobo-","asset":"reader-kobo-{version}-{board}.zip","max_size":"64MiB"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	kobo, err := firmware.NewSource("kobo-", "reader-kobo-{version}-{board}.zip")
	if err != nil {
		t.Fatal(err)
	}
	want := &Firmware{CacheDir: "/var/cache/fw", APIURL: "https://api.github.com", Sources: []FirmwareSource{
		{Board: "kobo", Source: kobo, Repo: "Crocmagnon/reader-kobo", MaxSize: 64 << 20},
		{Board: "x4pro", Source: xteinkSource(t), Repo: "Crocmagnon/reader-xteink", MaxSize: 8 << 20},
	}}
	if !reflect.DeepEqual(cfg.Firmware, want) {
		t.Fatalf("firmware = %+v, want %+v", cfg.Firmware, want)
	}
}

func TestConfig_FirmwareInvalid(t *testing.T) {
	const ok = `"repo":"o/r","tag_prefix":"p-","asset":"a-{version}.zip"`
	for name, content := range map[string]string{
		"empty":           `{"state_dir":"/s","firmware":{}}`,
		"repo no owner":   `{"state_dir":"/s","firmware":{"repo":"reader-xteink"}}`,
		"repo too deep":   `{"state_dir":"/s","firmware":{"repo":"a/b/c"}}`,
		"api_url":         `{"state_dir":"/s","firmware":{"repo":"o/r","api_url":"api.github.com"}}`,
		"legacy unknown":  `{"state_dir":"/s","firmware":{"repo":"o/r","kobo":{` + ok + `}}}`,
		"bad board":       `{"state_dir":"/s","firmware":{"X4":{` + ok + `}}}`,
		"no tag_prefix":   `{"state_dir":"/s","firmware":{"kobo":{"repo":"o/r","asset":"a-{version}.zip"}}}`,
		"no {version}":    `{"state_dir":"/s","firmware":{"kobo":{"repo":"o/r","tag_prefix":"p-","asset":"a.zip"}}}`,
		"source repo":     `{"state_dir":"/s","firmware":{"kobo":{"repo":"r","tag_prefix":"p-","asset":"a-{version}.zip"}}}`,
		"unknown field":   `{"state_dir":"/s","firmware":{"kobo":{` + ok + `,"tag":"x"}}}`,
		"max_size unit":   `{"state_dir":"/s","firmware":{"kobo":{` + ok + `,"max_size":"64MB"}}}`,
		"max_size zero":   `{"state_dir":"/s","firmware":{"kobo":{` + ok + `,"max_size":"0MiB"}}}`,
		"max_size number": `{"state_dir":"/s","firmware":{"kobo":{` + ok + `,"max_size":64}}}`,
		"not an object":   `{"state_dir":"/s","firmware":{"kobo":"o/r"}}`,
	} {
		if _, err := Load(write(t, content)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"1": 1, "512KiB": 512 << 10, "64MiB": 64 << 20, "1GiB": 1 << 30} {
		if got, err := parseSize(in); err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "MiB", "-1MiB", "1.5MiB", "64 MiB", "64mib", "99999999999GiB"} {
		if _, err := parseSize(bad); err == nil {
			t.Errorf("parseSize(%q) accepted", bad)
		}
	}
}

func TestConfig_Adobe(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "/creds")
	cfg, err := Load(write(t, `{"state_dir":"/s","adobe":{"device_file":"adobe-device",
		"activation_file":"/abs/activation","device_key_file":"adobe-devicesalt"}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := Adobe{DeviceFile: "/creds/adobe-device", ActivationFile: "/abs/activation", DeviceKeyFile: "/creds/adobe-devicesalt"}
	if cfg.Adobe == nil || *cfg.Adobe != want {
		t.Errorf("adobe = %+v, want %+v", cfg.Adobe, want)
	}
	if cfg, err = Load(write(t, `{"state_dir":"/s"}`)); err != nil || cfg.Adobe != nil {
		t.Errorf("absent: %+v, %v", cfg.Adobe, err)
	}
	_, err = Load(write(t, `{"state_dir":"/s","adobe":{"device_file":"d","activation_file":"a"}}`))
	if err == nil || err.Error() != "adobe: device_file, activation_file and device_key_file are required" {
		t.Errorf("partial: %v", err)
	}
}
