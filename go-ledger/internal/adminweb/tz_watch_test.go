package adminweb

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/config"
)

func TestTZAdminHasNoWatchRoutesOrTab(t *testing.T) {
	mux := New(config.Config{TZServer: true}, nil).routes()
	for _, path := range []string{"/admin/watch/save", "/admin/watch/remove"} {
		if _, pattern := mux.Handler(httptest.NewRequest(http.MethodPost, path, nil)); pattern != "" {
			t.Fatalf("watch endpoint registered: %s", pattern)
		}
	}
	for _, host := range []bool{true, false} {
		var buf bytes.Buffer
		if err := adminTemplate.Execute(&buf, pageData{TZServer: true, CanManageGlobal: host, CanConfigureReplyNotifications: true}); err != nil {
			t.Fatal(err)
		}
		for _, token := range []string{"地址监听", "监听地址", "/admin/watch/", `data-admin-tab-target="watch"`, `data-admin-tab="watch"`} {
			if strings.Contains(buf.String(), token) {
				t.Errorf("unexpected watcher control %q", token)
			}
		}
		if !strings.Contains(buf.String(), `data-admin-tab-target="replies"`) {
			t.Fatal("reply notification settings missing")
		}
	}
}
