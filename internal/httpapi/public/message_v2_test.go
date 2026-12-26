package public

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/httpapi/middleware"
	"github.com/luoye663/NotifyRelay/internal/ingest"
)

func TestV2TargetModes(t *testing.T) {
	api, db, token := newIngestAPI(t, 1000)
	handler := api.RoutesV2()
	if _, err := db.Write.Exec(`
		INSERT INTO channels(id,name,provider_type,enabled,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('phone','Phone','fake',1,10,10,1,1);
		INSERT INTO channel_short_ids VALUES ('mobile','phone',1)`); err != nil {
		t.Fatal(err)
	}
	updatePublicToken(t, api, func(item *auth.APIToken) {
		item.DefaultRouteKey = "immediate"
		item.AllowedChannelIDs = []string{"phone"}
	})
	for _, tc := range []struct {
		body, targets string
	}{
		{`{"content":"test","route_key":"  immediate  "}`, "channel"},
		{`{"content":"test","target_mode":"routes","channel_ids":[]}`, "channel"},
		{`{"content":"test","channel_ids":["mobile"]}`, "phone"},
		{`{"content":"test","route_key":"  ","channel_ids":["mobile"]}`, "phone"},
		{`{"content":"test","target_mode":"direct","route_key":"immediate","channel_ids":["mobile"]}`, "phone"},
		{`{"content":"test","target_mode":"both","route_key":"immediate","channel_ids":["mobile","phone"]}`, "channel,phone"},
		{`{"content":"test","target_mode":"both","channel_ids":["phone"]}`, "channel,phone"},
	} {
		res := performPublicRequest(handler, token, "/messages", []byte(tc.body), "")
		if res.Code != http.StatusAccepted {
			t.Fatalf("%s: %d %s", tc.body, res.Code, res.Body.String())
		}
		var envelope struct {
			Data ingest.MessageResult `json:"data"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		id := envelope.Data.MessageID
		if res.Header().Get("Location") != "/api/v2/messages/"+id {
			t.Fatalf("Location=%q", res.Header().Get("Location"))
		}
		var targets string
		err := db.Read.QueryRow(`SELECT group_concat(channel_id, ',') FROM (SELECT channel_id FROM deliveries WHERE message_id=? ORDER BY channel_id)`, id).Scan(&targets)
		if err != nil || targets != tc.targets {
			t.Fatalf("%s: targets=%q want=%q err=%v", tc.body, targets, tc.targets, err)
		}
	}
	updatePublicToken(t, api, func(item *auth.APIToken) {
		item.Scopes = []string{"messages:send", "messages:send:direct"}
	})
	res := performPublicRequest(handler, token, "/messages", []byte(`{"content":"test","target_mode":"both","channel_ids":["phone"]}`), "")
	if res.Code != 403 || !strings.Contains(res.Body.String(), "messages:send:routes-and-direct") {
		t.Fatalf("scope check: %d %s", res.Code, res.Body.String())
	}
}

func TestV2RejectsAmbiguousTargetsAndRollsBackBatch(t *testing.T) {
	api, db, token := newIngestAPI(t, 1000)
	handler := api.RoutesV2()
	for _, tc := range []struct {
		path, body string
		status     int
		field      string
	}{
		{"/messages", `{"content":"a","route_key":"ops","channel_ids":["channel"]}`, 422, "target_mode"},
		{"/messages", `{"content":"a","target_mode":"routes","channel_ids":["channel"]}`, 422, "channel_ids"},
		{"/messages", `{"content":"a","target_mode":"direct"}`, 422, "channel_ids"},
		{"/messages", `{"content":"a","target_mode":"both","channel_ids":[]}`, 422, "channel_ids"},
		{"/messages", `{"content":"a","target_mode":"other"}`, 422, "target_mode"},
		{"/messages", `{"content":"a","target_mode":null}`, 422, "target_mode"},
		{"/messages", `{"content":"a","also_apply_routes":true}`, 400, "also_apply_routes"},
		{"/messages?also_apply_routes=true", `{"content":"a"}`, 400, "INVALID_QUERY"},
		{"/messages?target_mode=direct", `{"content":"a"}`, 400, "INVALID_QUERY"},
		{"/messages/batch", `{"messages":[{"content":"a"},{"content":"b","route_key":"ops","channel_ids":["channel"]}]}`, 422, "messages[1].target_mode"},
		{"/messages/batch", `{"messages":[{"content":"a"},{"content":"b","channel_ids":["unknown"]}]}`, 403, "DIRECT_CHANNEL_DENIED"},
		{"/messages/batch", `{"atomic":false,"messages":[{"content":"a"}]}`, 422, "VALIDATION_FAILED"},
		{"/messages/batch", `{"atomic":null,"messages":[{"content":"a"}]}`, 422, "VALIDATION_FAILED"},
		{"/messages/batch", `{"messages":[]}`, 422, "VALIDATION_FAILED"},
	} {
		res := performPublicRequest(handler, token, tc.path, []byte(tc.body), "")
		if res.Code != tc.status || !strings.Contains(res.Body.String(), tc.field) {
			t.Fatalf("%s %s: %d %s", tc.path, tc.body, res.Code, res.Body.String())
		}
	}
	var count int
	if err := db.Read.QueryRow("SELECT count(*) FROM messages").Scan(&count); err != nil || count != 0 {
		t.Fatalf("rows after invalid requests: %d, %v", count, err)
	}
}

func TestVersionedBatchAndIdempotency(t *testing.T) {
	api, db, token := newIngestAPI(t, 1000)
	v1, v2 := api.Routes(), api.RoutesV2()
	request := func(handler http.Handler, path, body string, status int) string {
		t.Helper()
		res := performPublicRequest(handler, token, path, []byte(body), "")
		if res.Code != status {
			t.Fatalf("%s: %d %s", body, res.Code, res.Body.String())
		}
		return res.Body.String()
	}
	request(v1, "/messages", `{"content":"a","route_key":"immediate","channel_ids":["channel"],"also_apply_routes":true,"idempotency_key":"key"}`, 202)
	request(v1, "/messages", `{"content":"a","target_mode":"routes"}`, 400)
	request(v1, "/messages/batch", `{"messages":[{"content":"a"}]}`, 422)
	result := request(v2, "/messages/batch", `{"messages":[{"content":"a","route_key":" immediate ","channel_ids":["channel"],"target_mode":"both","idempotency_key":"key"},{"content":"b","route_key":" immediate ","target_mode":"routes"}]}`, 202)
	if !strings.Contains(result, `"deduplicated":true`) || !strings.Contains(result, `"deduplicated":false`) {
		t.Fatal(result)
	}
	request(v2, "/messages", `{"content":"a","route_key":"immediate","channel_ids":["channel"],"target_mode":"direct","idempotency_key":"key"}`, 409)
	request(v2, "/messages/batch", `{"atomic":true,"messages":[{"content":"c","channel_ids":["channel"],"target_mode":"direct"}]}`, 202)
	var messages, deliveries int
	if err := db.Read.QueryRow(`SELECT (SELECT count(*) FROM messages),(SELECT count(*) FROM deliveries)`).Scan(&messages, &deliveries); err != nil || messages != 3 || deliveries != 3 {
		t.Fatalf("messages=%d deliveries=%d err=%v", messages, deliveries, err)
	}
}

func TestV2RouteKeysAndSharedRateLimit(t *testing.T) {
	api, db, token := newIngestAPI(t, 4)
	updatePublicToken(t, api, func(item *auth.APIToken) { item.DefaultRouteKey = "immediate" })
	router := chi.NewRouter()
	router.Mount("/api/v1", api.Routes())
	router.Mount("/api/v2", api.RoutesV2())
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		values := url.Values{"route_key": {" immediate "}, "group_key": {"server"}, "content": {"hello"}}
		path, body := "/api/v2/push", values.Encode()
		if method == http.MethodGet {
			path, body = path+"?"+body, ""
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != 202 || !strings.HasPrefix(res.Header().Get("Location"), "/api/v2/messages/") {
			t.Fatalf("push: %d %s", res.Code, res.Body.String())
		}
		status := httptest.NewRequest(http.MethodGet, res.Header().Get("Location"), nil)
		status.Header.Set("Authorization", "Bearer "+token)
		check := httptest.NewRecorder()
		router.ServeHTTP(check, status)
		if check.Code != 200 || !strings.Contains(check.Body.String(), "delivery_summary") {
			t.Fatalf("status: %d %s", check.Code, check.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v2/messages?route_key=%20%20", strings.NewReader("text"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("X-Group-Key", "server")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != 202 {
		t.Fatal(res.Body.String())
	}
	var count int
	if err := db.Read.QueryRow(`SELECT count(*) FROM messages WHERE route_key='immediate' AND group_key='server'`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("normalized messages=%d err=%v", count, err)
	}
	legacy := performPublicRequest(router, token, "/api/v1/messages", []byte(`{"content":"old","route_key":" immediate "}`), "")
	if legacy.Code != 202 || !strings.Contains(legacy.Body.String(), "no_route") {
		t.Fatal(legacy.Body.String())
	}
	if limited := performPublicRequest(router, token, "/api/v2/messages", []byte(`{"content":"over"}`), ""); limited.Code != 429 {
		t.Fatalf("rate limit: %d %s", limited.Code, limited.Body.String())
	}
}

func TestV2BatchBodyLimit(t *testing.T) {
	api, _, token := newIngestAPI(t, 1000)
	router := chi.NewRouter()
	router.Use(middleware.APIBodyLimit)
	router.Mount("/api/v2", api.RoutesV2())
	// 超过单条的 1 MiB 限制，仍在批量接口的 10 MiB 限制内。
	body := `{"messages":[` + strings.Repeat(`{"content":"`+strings.Repeat("a", 64<<10)+`"},`, 16) + `{"content":"last"}]}`
	if res := performPublicRequest(router, token, "/api/v2/messages/batch", []byte(body), ""); res.Code != 202 {
		t.Fatalf("%d %s", res.Code, res.Body.String())
	}
}

func TestV2UnicodeLimits(t *testing.T) {
	api, _, token := newIngestAPI(t, 1000)
	handler := api.RoutesV2()
	key := strings.Repeat("界", 256)
	content := strings.Repeat("界", (64<<10)/3) + "a"
	for _, tc := range []struct {
		key, content string
		status       int
	}{
		{" " + key + " ", content, 202},
		{key + "界", "ok", 422},
		{key, content + "b", 422},
	} {
		body, err := json.Marshal(map[string]string{"route_key": tc.key, "content": tc.content})
		if err != nil {
			t.Fatal(err)
		}
		res := performPublicRequest(handler, token, "/messages", body, "")
		if res.Code != tc.status {
			t.Fatalf("route key=%d runes, body=%d bytes: %d %s", len([]rune(tc.key)), len(tc.content), res.Code, res.Body.String())
		}
	}
}
