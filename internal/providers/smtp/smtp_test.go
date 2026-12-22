package smtp

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers"
)

type serverOptions struct {
	directTLS     bool
	startTLS      bool
	auth          []string
	username      string
	password      string
	authCode      int
	authStage     string
	failCommand   string
	failCode      int
	stallGreeting bool
}

type smtpCapture struct {
	mu         sync.Mutex
	mailFrom   string
	recipients []string
	message    []byte
	auth       string
	calls      atomic.Int32
}

type smtpServer struct {
	listener net.Listener
	tls      *tlsMaterial
	options  serverOptions
	capture  smtpCapture
	done     chan struct{}
}

type tlsMaterial struct {
	config *tls.Config
	roots  *x509.CertPool
}

func TestSTARTTLSMIMEEnvelopeAndStableIdentity(t *testing.T) {
	server := newSMTPServer(t, serverOptions{startTLS: true})
	provider := testProvider(t, Options{RootCAs: server.tls.roots, Now: func() time.Time { return time.Date(2026, 8, 1, 12, 34, 56, 0, time.UTC) }, Random: sequence("message-token", "boundary-token")})
	config := smtpConfig(server, "starttls")
	config["from_name"] = "通知中继"
	config["to"] = []any{"to@example.com"}
	config["cc"] = []any{"cc@example.com"}
	config["bcc"] = []any{"hidden@example.com"}
	config["reply_to"] = "reply@example.com"
	config["subject_prefix"] = "[告警] "
	config["send_html"] = true
	if err := provider.ValidateConfig(context.Background(), config); err != nil {
		t.Fatal(err)
	}
	rendered, err := provider.Render(context.Background(), providers.RenderInput{Config: config}, providers.CompiledTemplate{Value: providers.TemplateOutput{Format: "html", Subject: "服务异常", Body: "<h2>失败 &amp; 重试</h2><p>详情</p>"}})
	if err != nil {
		t.Fatal(err)
	}
	first := rendered.Value.(map[string]any)
	if first["message_id"] != "<message-token@localhost>" || first["date"] != "Sat, 01 Aug 2026 12:34:56 +0000" || first["subject"] != "[告警] 服务异常" {
		t.Fatalf("rendered identity = %#v", first)
	}
	result := provider.Send(context.Background(), config, rendered)
	if !result.Success || result.ProviderMessageID != "<message-token@localhost>" {
		t.Fatalf("send result = %+v", result)
	}
	server.capture.mu.Lock()
	recipients := append([]string(nil), server.capture.recipients...)
	raw := append([]byte(nil), server.capture.message...)
	server.capture.mu.Unlock()
	if strings.Join(recipients, ",") != "to@example.com,cc@example.com,hidden@example.com" {
		t.Fatalf("envelope recipients = %v", recipients)
	}
	if strings.Contains(strings.ToLower(string(raw)), "bcc:") {
		t.Fatal("Bcc leaked into MIME headers")
	}
	message, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	decodedSubject, _ := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
	decodedFrom, _ := new(mime.WordDecoder).DecodeHeader(message.Header.Get("From"))
	if decodedSubject != "[告警] 服务异常" || !strings.Contains(decodedFrom, "通知中继") || message.Header.Get("Reply-To") != "reply@example.com" {
		t.Fatalf("headers subject=%q from=%q reply=%q", decodedSubject, decodedFrom, message.Header.Get("Reply-To"))
	}
	mediaType, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" || params["boundary"] != "notifyrelay-boundary-token" {
		t.Fatalf("content type = %q %#v err=%v", mediaType, params, err)
	}
	parts := multipart.NewReader(message.Body, params["boundary"])
	wantTypes := []string{"text/plain", "text/html"}
	for _, wantType := range wantTypes {
		part, partErr := parts.NextPart()
		if partErr != nil {
			t.Fatal(partErr)
		}
		partType, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		body, _ := io.ReadAll(part)
		if partType != wantType || !strings.Contains(string(body), map[string]string{"text/plain": "失败 & 重试", "text/html": "<h2>失败 &amp; 重试</h2>"}[wantType]) {
			t.Fatalf("part type=%q body=%q", partType, body)
		}
	}
	if _, err := parts.NextPart(); err != io.EOF {
		t.Fatalf("extra MIME part err=%v", err)
	}
	second := provider.Send(context.Background(), config, rendered)
	if !second.Success || second.ProviderMessageID != result.ProviderMessageID {
		t.Fatalf("retry changed identity: first=%+v second=%+v", result, second)
	}
}

func TestDirectTLSPlainAndAuthenticationMechanisms(t *testing.T) {
	tests := []struct {
		name      string
		security  string
		server    serverOptions
		username  string
		password  string
		wantAuth  string
		wantCode  string
		wantRetry bool
	}{
		{name: "direct tls plain auth", security: "tls", server: serverOptions{directTLS: true, auth: []string{"PLAIN"}, username: "relay", password: "secret"}, username: "relay", password: "secret", wantAuth: "PLAIN"},
		{name: "starttls login auth", security: "starttls", server: serverOptions{startTLS: true, auth: []string{"LOGIN"}, username: "relay", password: "secret"}, username: "relay", password: "secret", wantAuth: "LOGIN"},
		{name: "plain without auth", security: "plain", server: serverOptions{}, wantAuth: ""},
		{name: "auth failure permanent", security: "starttls", server: serverOptions{startTLS: true, auth: []string{"PLAIN"}, authCode: 535}, username: "relay", password: "secret", wantAuth: "PLAIN", wantCode: "AUTH_FAILED"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := newSMTPServer(t, test.server)
			provider := testProvider(t, Options{RootCAs: server.tls.roots, Random: sequence("id", "boundary")})
			cfg := smtpConfig(server, test.security)
			cfg["username"], cfg["password"] = test.username, test.password
			if err := provider.ValidateConfig(context.Background(), cfg); err != nil {
				t.Fatal(err)
			}
			result := sendText(t, provider, cfg)
			if test.wantCode == "" && !result.Success {
				t.Fatalf("result = %+v", result)
			}
			if test.wantCode != "" && (result.ProviderCode != test.wantCode || result.Retryable != test.wantRetry) {
				t.Fatalf("result = %+v", result)
			}
			server.capture.mu.Lock()
			auth := server.capture.auth
			server.capture.mu.Unlock()
			if auth != test.wantAuth {
				t.Fatalf("auth=%q, want %q", auth, test.wantAuth)
			}
		})
	}
}

func TestAuthenticationReplyClassificationAtEveryChallenge(t *testing.T) {
	tests := []struct {
		mechanism string
		stage     string
		code      int
	}{
		{mechanism: "PLAIN", stage: "initial", code: 454},
		{mechanism: "PLAIN", stage: "initial", code: 535},
		{mechanism: "LOGIN", stage: "initial", code: 454},
		{mechanism: "LOGIN", stage: "initial", code: 535},
		{mechanism: "LOGIN", stage: "username", code: 454},
		{mechanism: "LOGIN", stage: "username", code: 535},
		{mechanism: "LOGIN", stage: "password", code: 454},
		{mechanism: "LOGIN", stage: "password", code: 535},
	}
	for _, test := range tests {
		name := strings.ToLower(test.mechanism) + " " + test.stage + " " + strconv.Itoa(test.code)
		t.Run(name, func(t *testing.T) {
			username, password := "relay-user", "smtp-password-credential"
			server := newSMTPServer(t, serverOptions{startTLS: true, auth: []string{test.mechanism}, username: username, password: password, authCode: test.code, authStage: test.stage})
			provider := testProvider(t, Options{RootCAs: server.tls.roots, Random: sequence("id")})
			cfg := smtpConfig(server, "starttls")
			cfg["username"], cfg["password"] = username, password
			result := sendText(t, provider, cfg)
			wantCode, wantRetry := "AUTH_FAILED", false
			if test.code == 454 {
				wantCode, wantRetry = "AUTH_TEMPORARY", true
			}
			if result.ProviderCode != wantCode || result.HTTPStatus != test.code || result.Retryable != wantRetry {
				t.Fatalf("result = %+v", result)
			}
			combined := fmt.Sprint(result.Err) + result.ResponseExcerpt + result.ProviderCode
			for _, credential := range []string{username, password, base64.StdEncoding.EncodeToString([]byte(username)), base64.StdEncoding.EncodeToString([]byte(password))} {
				if strings.Contains(combined, credential) {
					t.Fatalf("credential leaked in result: %q", combined)
				}
			}
		})
	}
}

func TestAuthenticationContextTakesPriorityOverSMTPReply(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if result := authFailure(canceled, &textproto.Error{Code: 454, Msg: "temporary"}); result.ProviderCode != "CONTEXT_CANCELED" || !result.Retryable {
		t.Fatalf("canceled result = %+v", result)
	}
	timedOut, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	if result := authFailure(timedOut, &textproto.Error{Code: 454, Msg: "temporary"}); result.ProviderCode != "TIMEOUT" || !result.Retryable {
		t.Fatalf("timeout result = %+v", result)
	}
}

func TestTLSVerificationSTARTTLSAdvertisementAndSMTPClassification(t *testing.T) {
	t.Run("untrusted certificate", func(t *testing.T) {
		server := newSMTPServer(t, serverOptions{directTLS: true})
		provider := testProvider(t, Options{RootCAs: x509.NewCertPool(), Random: sequence("id")})
		result := sendText(t, provider, smtpConfig(server, "tls"))
		if result.ProviderCode != "SMTP_TLS_VERIFY_FAILED" || result.Retryable {
			t.Fatalf("result = %+v", result)
		}
	})
	t.Run("missing starttls", func(t *testing.T) {
		server := newSMTPServer(t, serverOptions{})
		provider := testProvider(t, Options{RootCAs: server.tls.roots, Random: sequence("id")})
		result := sendText(t, provider, smtpConfig(server, "starttls"))
		if result.ProviderCode != "STARTTLS_UNAVAILABLE" || result.Retryable {
			t.Fatalf("result = %+v", result)
		}
	})
	for _, phase := range []string{"MAIL", "RCPT", "DATA", "DOT"} {
		for _, code := range []int{450, 550} {
			t.Run(phase+" "+strconv.Itoa(code), func(t *testing.T) {
				server := newSMTPServer(t, serverOptions{failCommand: phase, failCode: code})
				provider := testProvider(t, Options{Random: sequence("id")})
				result := sendText(t, provider, smtpConfig(server, "plain"))
				expectedPhase := phase
				if expectedPhase == "DOT" {
					expectedPhase = "DATA"
				}
				if result.HTTPStatus != code || result.ProviderCode != fmt.Sprintf("SMTP_%s_%dXX", expectedPhase, code/100) || result.Retryable != (code == 450) {
					t.Fatalf("result=%+v", result)
				}
				if phase != "DOT" && len(server.capture.message) != 0 {
					t.Fatalf("message was sent after %s rejection", phase)
				}
			})
		}
	}
	t.Run("quit rejection after acceptance", func(t *testing.T) {
		server := newSMTPServer(t, serverOptions{failCommand: "QUIT", failCode: 550})
		provider := testProvider(t, Options{Random: sequence("id")})
		result := sendText(t, provider, smtpConfig(server, "plain"))
		if !result.Success || len(server.capture.message) == 0 {
			t.Fatalf("accepted message became failure: %+v", result)
		}
	})
}

func TestValidationRejectsInjectionDisplayNamesDuplicatesAndPlainCredentials(t *testing.T) {
	server := newSMTPServer(t, serverOptions{})
	provider := testProvider(t, Options{})
	tests := []func(map[string]any){
		func(cfg map[string]any) { cfg["from_address"] = "Relay <relay@example.com>" },
		func(cfg map[string]any) { cfg["to"] = []any{"Ops <ops@example.com>"} },
		func(cfg map[string]any) { cfg["to"] = []any{"ops@example.com", "ops@example.com"} },
		func(cfg map[string]any) { cfg["to"] = []any{""} },
		func(cfg map[string]any) { cfg["reply_to"] = "reply@example.com\r\nBcc:x@example.com" },
		func(cfg map[string]any) { cfg["subject_prefix"] = "ok\nBcc: x@example.com" },
		func(cfg map[string]any) { cfg["host"] = "localhost\x00.example" },
		func(cfg map[string]any) {
			cfg["security"], cfg["username"], cfg["password"] = "plain", "relay", "secret"
		},
	}
	for index, mutate := range tests {
		cfg := smtpConfig(server, "plain")
		mutate(cfg)
		if err := provider.ValidateConfig(context.Background(), cfg); err == nil {
			t.Errorf("case %d was accepted", index)
		}
	}
	if _, err := provider.Render(context.Background(), providers.RenderInput{Config: map[string]any{"host": "localhost", "subject_prefix": "bad\r\n"}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Subject: "subject", Body: "body"}}); err == nil {
		t.Fatal("render accepted injected subject")
	}
}

func TestRenderRejectsExpandedFinalPartsAndPayload(t *testing.T) {
	provider := testProvider(t, Options{Random: sequence("id", "boundary")})
	tests := []struct {
		name     string
		format   string
		body     string
		sendHTML bool
	}{
		{name: "escaped html part", format: "text", body: strings.Repeat("&", MaxBodyBytes/2), sendHTML: true},
		{name: "normalized text part", format: "text", body: strings.Repeat("\n", MaxBodyBytes/2+1)},
		{name: "combined snapshot", format: "html", body: strings.Repeat("x", MaxPayloadBytes/2), sendHTML: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := provider.Render(context.Background(), providers.RenderInput{Config: map[string]any{"host": "localhost", "send_html": test.sendHTML}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Format: test.format, Subject: "Ready", Body: test.body}})
			if err == nil || !strings.Contains(err.Error(), "PAYLOAD_TOO_LARGE") {
				t.Fatalf("render error = %v", err)
			}
		})
	}

	server := newSMTPServer(t, serverOptions{})
	cfg := smtpConfig(server, "plain")
	oversized := providers.RenderedPayload{Value: map[string]any{"subject": "Ready", "text": "body", "html": strings.Repeat("&", MaxBodyBytes+1), "message_id": "<fixed@localhost>", "date": "Sat, 01 Aug 2026 12:34:56 +0000", "boundary": "notifyrelay-fixed"}}
	result := provider.Send(context.Background(), cfg, oversized)
	if result.ProviderCode != "PAYLOAD_INVALID" || result.Retryable || server.capture.calls.Load() != 0 {
		t.Fatalf("defensive send result=%+v calls=%d", result, server.capture.calls.Load())
	}
}

func TestSocketDeadlineBeforeContextTimer(t *testing.T) {
	ctx := context.Background()
	timeout := &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}
	for _, result := range []providers.SendResult{
		protocolFailure(ctx, "GREETING", timeout, true),
		networkFailure(ctx, timeout, true),
		networkFailure(ctx, fmt.Errorf("dial: %w", context.DeadlineExceeded), false),
	} {
		if result.ProviderCode != "TIMEOUT" || !result.Retryable {
			t.Fatalf("deadline result = %+v", result)
		}
	}
	if result := protocolFailure(ctx, "GREETING", io.EOF, true); result.ProviderCode != "SMTP_GREETING_IO_ERROR" {
		t.Fatalf("unexpected EOF result = %+v", result)
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if result := protocolFailure(ctx, "GREETING", timeout, true); result.ProviderCode != "CONTEXT_CANCELED" {
		t.Fatalf("canceled result = %+v", result)
	}
}

func TestContextCancellationInterruptsSession(t *testing.T) {
	server := newSMTPServer(t, serverOptions{stallGreeting: true})
	provider := testProvider(t, Options{Random: sequence("id")})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	result := sendTextContext(t, ctx, provider, smtpConfig(server, "plain"))
	if result.ProviderCode != "TIMEOUT" || !result.Retryable || time.Since(started) > time.Second {
		t.Fatalf("result=%+v duration=%s", result, time.Since(started))
	}
}

func testProvider(t *testing.T, options Options) Provider {
	t.Helper()
	return New(testDefinition(), options)
}

func testDefinition() providers.ProviderDefinition {
	field := func(key, fieldType string, required bool) providers.FormField {
		return providers.FormField{Key: key, Label: key, Type: fieldType, Required: required, Secret: key == "password", WriteOnly: key == "password"}
	}
	security := field("security", "select", true)
	security.Options = []providers.FormOption{{Label: "TLS", Value: "tls"}, {Label: "STARTTLS", Value: "starttls"}, {Label: "Plain", Value: "plain"}}
	return providers.ProviderDefinition{Type: "smtp", DisplayName: "SMTP", SchemaVersion: 1, Form: providers.FormSchema{Version: 1, Sections: []providers.FormSection{
		{Key: "connection", Title: "Connection", Fields: []providers.FormField{field("host", "text", true), field("port", "number", true), security, field("username", "text", false), field("password", "secret", false)}},
		{Key: "addresses", Title: "Addresses", Fields: []providers.FormField{field("from_address", "email", true), field("from_name", "text", false), field("to", "email_list", true), field("cc", "email_list", false), field("bcc", "email_list", false), field("reply_to", "email", false)}},
		{Key: "message", Title: "Message", Fields: []providers.FormField{field("subject_prefix", "text", false), field("send_html", "switch", false)}},
	}}, DefaultRateLimit: providers.RateLimitConfig{RatePerSecond: 5, Burst: 5, MaxConcurrency: 2}, DefaultTimeoutMS: 30000, DefaultMaxAttempts: 8, SupportedFormats: []string{"text", "html"}}
}

func smtpConfig(server *smtpServer, security string) map[string]any {
	_, portText, _ := net.SplitHostPort(server.listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	return map[string]any{"host": "localhost", "port": port, "security": security, "username": "", "password": "", "from_address": "relay@example.com", "from_name": "", "to": []any{"ops@example.com"}, "cc": []any{}, "bcc": []any{}, "reply_to": "", "subject_prefix": "", "send_html": false}
}

func sendText(t *testing.T, provider Provider, cfg map[string]any) providers.SendResult {
	t.Helper()
	return sendTextContext(t, context.Background(), provider, cfg)
}

func sendTextContext(t *testing.T, ctx context.Context, provider Provider, cfg map[string]any) providers.SendResult {
	t.Helper()
	rendered, err := provider.Render(ctx, providers.RenderInput{Config: cfg}, providers.CompiledTemplate{Value: providers.TemplateOutput{Format: "text", Subject: "Ready", Body: "line one\nline two"}})
	if err != nil {
		t.Fatal(err)
	}
	return provider.Send(ctx, cfg, rendered)
}

func sequence(values ...string) func() (string, error) {
	var index atomic.Int32
	return func() (string, error) {
		current := int(index.Add(1)) - 1
		if current >= len(values) {
			return values[len(values)-1], nil
		}
		return values[current], nil
	}
}

func newSMTPServer(t *testing.T, options serverOptions) *smtpServer {
	t.Helper()
	material := newTLSMaterial(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &smtpServer{listener: listener, tls: material, options: options, done: make(chan struct{})}
	go server.serve()
	t.Cleanup(func() {
		_ = listener.Close()
		<-server.done
	})
	return server
}

func (s *smtpServer) serve() {
	defer close(s.done)
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.capture.calls.Add(1)
		go s.handle(conn)
	}
}

func (s *smtpServer) handle(raw net.Conn) {
	defer raw.Close()
	var conn net.Conn = raw
	if s.options.directTLS {
		tlsConn := tls.Server(raw, s.tls.config)
		if tlsConn.Handshake() != nil {
			return
		}
		conn = tlsConn
	}
	if s.options.stallGreeting {
		var discard [1]byte
		_, _ = raw.Read(discard[:])
		return
	}
	reader, writer := textproto.NewReader(bufio.NewReader(conn)), bufio.NewWriter(conn)
	writeSMTP(writer, "220 local.test ESMTP")
	secure := s.options.directTLS
	for {
		line, err := reader.ReadLine()
		if err != nil {
			return
		}
		command, argument := splitCommand(line)
		if s.options.failCommand == command {
			writeSMTP(writer, fmt.Sprintf("%d rejected", s.options.failCode))
			continue
		}
		switch command {
		case "EHLO":
			capabilities := []string{"250-local.test"}
			if s.options.startTLS && !secure {
				capabilities = append(capabilities, "250-STARTTLS")
			}
			if secure && len(s.options.auth) > 0 {
				capabilities = append(capabilities, "250-AUTH "+strings.Join(s.options.auth, " "))
			}
			capabilities = append(capabilities, "250 SIZE 10485760")
			writeSMTP(writer, strings.Join(capabilities, "\r\n"))
		case "STARTTLS":
			writeSMTP(writer, "220 ready")
			tlsConn := tls.Server(conn, s.tls.config)
			if tlsConn.Handshake() != nil {
				return
			}
			conn, secure = tlsConn, true
			reader, writer = textproto.NewReader(bufio.NewReader(conn)), bufio.NewWriter(conn)
		case "AUTH":
			mechanism := strings.ToUpper(strings.Fields(argument)[0])
			s.capture.mu.Lock()
			s.capture.auth = mechanism
			s.capture.mu.Unlock()
			if s.options.authCode != 0 && (s.options.authStage == "" || s.options.authStage == "initial") {
				writeSMTP(writer, fmt.Sprintf("%d authentication failed %s", s.options.authCode, argument))
				continue
			}
			if mechanism == "PLAIN" {
				parts := strings.Fields(argument)
				credential := ""
				if len(parts) > 1 {
					decoded, _ := base64.StdEncoding.DecodeString(parts[1])
					credential = string(decoded)
				}
				if credential != "\x00"+s.options.username+"\x00"+s.options.password {
					writeSMTP(writer, "535 authentication failed")
				} else {
					writeSMTP(writer, "235 authenticated")
				}
			} else {
				writeSMTP(writer, "334 VXNlcm5hbWU6")
				encodedUser, _ := reader.ReadLine()
				if s.options.authCode != 0 && s.options.authStage == "username" {
					writeSMTP(writer, fmt.Sprintf("%d authentication failed %s", s.options.authCode, encodedUser))
					continue
				}
				writeSMTP(writer, "334 UGFzc3dvcmQ6")
				encodedPassword, _ := reader.ReadLine()
				if s.options.authCode != 0 && s.options.authStage == "password" {
					writeSMTP(writer, fmt.Sprintf("%d authentication failed %s", s.options.authCode, encodedPassword))
					continue
				}
				user, _ := base64.StdEncoding.DecodeString(encodedUser)
				password, _ := base64.StdEncoding.DecodeString(encodedPassword)
				if string(user) != s.options.username || string(password) != s.options.password {
					writeSMTP(writer, "535 authentication failed")
				} else {
					writeSMTP(writer, "235 authenticated")
				}
			}
		case "MAIL":
			s.capture.mu.Lock()
			s.capture.mailFrom = argument
			s.capture.mu.Unlock()
			writeSMTP(writer, "250 ok")
		case "RCPT":
			recipient := strings.TrimSuffix(strings.TrimPrefix(argument, "TO:<"), ">")
			s.capture.mu.Lock()
			s.capture.recipients = append(s.capture.recipients, recipient)
			s.capture.mu.Unlock()
			writeSMTP(writer, "250 ok")
		case "DATA":
			writeSMTP(writer, "354 continue")
			message, readErr := reader.ReadDotBytes()
			if readErr != nil {
				return
			}
			s.capture.mu.Lock()
			s.capture.message = message
			s.capture.mu.Unlock()
			if s.options.failCommand == "DOT" {
				writeSMTP(writer, fmt.Sprintf("%d rejected", s.options.failCode))
			} else {
				writeSMTP(writer, "250 queued")
			}
		case "RSET":
			writeSMTP(writer, "250 reset")
		case "QUIT":
			writeSMTP(writer, "221 bye")
			return
		default:
			writeSMTP(writer, "500 unsupported")
		}
	}
}

func writeSMTP(writer *bufio.Writer, response string) {
	_, _ = writer.WriteString(response + "\r\n")
	_ = writer.Flush()
}

func splitCommand(line string) (string, string) {
	parts := strings.SplitN(line, " ", 2)
	if len(parts) == 1 {
		return strings.ToUpper(parts[0]), ""
	}
	return strings.ToUpper(parts[0]), parts[1]
}

func newTLSMaterial(t *testing.T) *tlsMaterial {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	certificate, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certPEM)
	return &tlsMaterial{config: &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12}, roots: roots}
}
