// Package smtp implements SMTP email delivery.
package smtp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"

	"github.com/luoye663/NotifyRelay/internal/providers"
)

const (
	MaxSubjectBytes = 512
	MaxBodyBytes    = 1 << 20
	MaxPayloadBytes = 1 << 20
)

type Options struct {
	RootCAs *x509.CertPool
	Now     func() time.Time
	Random  func() (string, error)
	Dialer  *net.Dialer
}

type Provider struct {
	definition providers.ProviderDefinition
	options    Options
}

type payload struct {
	Subject   string `json:"subject"`
	Text      string `json:"text"`
	HTML      string `json:"html,omitempty"`
	MessageID string `json:"message_id"`
	Date      string `json:"date"`
	Boundary  string `json:"boundary,omitempty"`
}

type config struct {
	Host          string
	Port          int
	Security      string
	Username      string
	Password      string
	FromAddress   string
	FromName      string
	To            []string
	CC            []string
	BCC           []string
	ReplyTo       string
	SubjectPrefix string
	SendHTML      bool
}

func New(definition providers.ProviderDefinition, options Options) Provider {
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.Random == nil {
		options.Random = randomID
	}
	if options.Dialer == nil {
		options.Dialer = &net.Dialer{}
	}
	return Provider{definition: definition, options: options}
}

func (p Provider) Type() string                             { return "smtp" }
func (p Provider) Definition() providers.ProviderDefinition { return p.definition }

func (p Provider) DecodeConfig(raw []byte, secrets map[string]string) (any, error) {
	values := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&values); err != nil {
		return nil, errors.New("SMTP configuration is invalid")
	}
	for key := range secrets {
		if key != "password" {
			return nil, errors.New("SMTP configuration contains an unknown secret")
		}
	}
	if password := secrets["password"]; password != "" {
		values["password"] = password
	}
	return values, nil
}

func (p Provider) ValidateConfig(_ context.Context, value any) error {
	values, ok := value.(map[string]any)
	if !ok {
		return errors.New("SMTP configuration must be an object")
	}
	if err := providers.ValidateConfig(p.definition.Form, values); err != nil {
		return err
	}
	cfg, err := decode(values)
	if err != nil {
		return err
	}
	if !validHost(cfg.Host) {
		return errors.New("SMTP host is invalid")
	}
	if cfg.Security != "tls" && cfg.Security != "starttls" && cfg.Security != "plain" {
		return errors.New("SMTP security mode is invalid")
	}
	if invalidHeaderValue(cfg.Username) || invalidHeaderValue(cfg.Password) {
		return errors.New("SMTP credentials are invalid")
	}
	if cfg.Username == "" && cfg.Password != "" {
		return errors.New("SMTP password requires a username")
	}
	if cfg.Security == "plain" && cfg.Username != "" {
		return errors.New("SMTP authentication requires TLS or STARTTLS")
	}
	if invalidHeaderValue(cfg.FromName) || invalidHeaderValue(cfg.SubjectPrefix) || invalidHeaderControl(cfg.FromName) || invalidHeaderControl(cfg.SubjectPrefix) {
		return errors.New("SMTP header value is invalid")
	}
	if _, err := strictAddress(cfg.FromAddress); err != nil {
		return errors.New("SMTP from address is invalid")
	}
	if cfg.ReplyTo != "" {
		if _, err := strictAddress(cfg.ReplyTo); err != nil {
			return errors.New("SMTP reply-to address is invalid")
		}
	}
	seen := map[string]bool{}
	count := 0
	for _, group := range [][]string{cfg.To, cfg.CC, cfg.BCC} {
		for _, value := range group {
			address, parseErr := strictAddress(value)
			if parseErr != nil {
				return errors.New("SMTP recipient address is invalid")
			}
			key := strings.ToLower(address)
			if seen[key] {
				return errors.New("SMTP recipient addresses must be unique")
			}
			seen[key] = true
			count++
		}
	}
	if count == 0 || len(cfg.To) == 0 {
		return errors.New("SMTP requires at least one To recipient")
	}
	return nil
}

func (p Provider) MigrateConfig(_ context.Context, version int, raw []byte) ([]byte, int, error) {
	if version != p.definition.SchemaVersion {
		return nil, version, fmt.Errorf("unsupported schema version %d", version)
	}
	return raw, version, nil
}

func (p Provider) Render(_ context.Context, input providers.RenderInput, compiled providers.CompiledTemplate) (providers.RenderedPayload, error) {
	output, ok := compiled.Value.(providers.TemplateOutput)
	if !ok {
		return providers.RenderedPayload{}, errors.New("SMTP render requires template output")
	}
	subject := text(input.Config, "subject_prefix") + output.Subject
	if invalidHeaderValue(subject) || invalidHeaderControl(subject) || len(subject) > MaxSubjectBytes {
		return providers.RenderedPayload{}, errors.New("SMTP subject is invalid or exceeds 512 bytes")
	}
	host := text(input.Config, "host")
	if !validHost(host) {
		return providers.RenderedPayload{}, errors.New("SMTP host is invalid")
	}
	if len(output.Body) > MaxBodyBytes {
		return providers.RenderedPayload{}, errors.New("PAYLOAD_TOO_LARGE: SMTP body exceeds 1 MiB")
	}
	item := payload{Subject: subject, Text: normalizeCRLF(output.Body)}
	if boolean(input.Config, "send_html") {
		if output.Format == "html" {
			item.HTML = normalizeCRLF(output.Body)
			item.Text = normalizeCRLF(htmlToText(output.Body))
			if strings.TrimSpace(item.Text) == "" {
				item.Text = subject
			}
		} else {
			item.HTML = "<pre>" + html.EscapeString(output.Body) + "</pre>"
		}
	}
	if len(item.Text) > MaxBodyBytes || len(item.HTML) > MaxBodyBytes {
		return providers.RenderedPayload{}, errors.New("PAYLOAD_TOO_LARGE: SMTP MIME part exceeds 1 MiB")
	}
	messageIDToken, err := p.options.Random()
	if err != nil || !validToken(messageIDToken) {
		return providers.RenderedPayload{}, errors.New("SMTP Message-ID could not be generated")
	}
	item.MessageID = "<" + messageIDToken + "@" + host + ">"
	item.Date = p.options.Now().Format(time.RFC1123Z)
	if item.HTML != "" {
		boundary, boundaryErr := p.options.Random()
		if boundaryErr != nil || !validToken(boundary) || len("notifyrelay-")+len(boundary) > 70 {
			return providers.RenderedPayload{}, errors.New("SMTP MIME boundary could not be generated")
		}
		item.Boundary = "notifyrelay-" + boundary
	}
	result := map[string]any{"subject": item.Subject, "text": item.Text, "message_id": item.MessageID, "date": item.Date}
	if item.HTML != "" {
		result["html"], result["boundary"] = item.HTML, item.Boundary
	}
	raw, err := json.Marshal(result)
	if err != nil || len(raw) > MaxPayloadBytes {
		return providers.RenderedPayload{}, errors.New("PAYLOAD_TOO_LARGE: SMTP payload exceeds 1 MiB")
	}
	return providers.RenderedPayload{Value: result}, nil
}

func (p Provider) Send(ctx context.Context, value any, rendered providers.RenderedPayload) providers.SendResult {
	values, ok := value.(map[string]any)
	if !ok {
		return failure("CONFIG_INVALID", false, errors.New("SMTP configuration is invalid"))
	}
	cfg, err := decode(values)
	if err != nil {
		return failure("CONFIG_INVALID", false, errors.New("SMTP configuration is invalid"))
	}
	if err := p.ValidateConfig(ctx, values); err != nil {
		return failure("CONFIG_INVALID", false, errors.New("SMTP configuration is invalid"))
	}
	item, err := decodePayload(rendered.Value)
	if err != nil || validatePayload(item) != nil {
		return failure("PAYLOAD_INVALID", false, errors.New("SMTP payload is invalid"))
	}
	message, err := buildMessage(cfg, item)
	if err != nil {
		return failure("PAYLOAD_INVALID", false, errors.New("SMTP message could not be encoded"))
	}
	session, early := p.connect(ctx, cfg)
	if early != nil {
		return *early
	}
	defer session.close()
	if cfg.Username != "" {
		if result := session.authenticate(cfg.Username, cfg.Password); result != nil {
			return *result
		}
	}
	if result := session.send(cfg, message); result != nil {
		return *result
	}
	_ = session.quit()
	return providers.SendResult{Success: true, ProviderCode: "OK", ProviderMessageID: item.MessageID}
}

type session struct {
	ctx          context.Context
	conn         net.Conn
	text         *textproto.Conn
	capabilities map[string]bool
	done         chan struct{}
	stopOnce     chan struct{}
}

func (p Provider) connect(ctx context.Context, cfg config) (*session, *providers.SendResult) {
	address := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	tlsConfig := &tls.Config{ServerName: cfg.Host, RootCAs: p.options.RootCAs, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	var err error
	if cfg.Security == "tls" {
		dialer := tls.Dialer{NetDialer: p.options.Dialer, Config: tlsConfig}
		conn, err = dialer.DialContext(ctx, "tcp", address)
	} else {
		conn, err = p.options.Dialer.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		result := networkFailure(ctx, err, cfg.Security == "tls")
		return nil, &result
	}
	s := newSession(ctx, conn)
	if _, _, err = s.text.ReadResponse(220); err != nil {
		s.close()
		result := protocolFailure(ctx, "GREETING", err, true)
		return nil, &result
	}
	if result := s.ehlo(); result != nil {
		s.close()
		return nil, result
	}
	if cfg.Security == "starttls" {
		if !s.capabilities["STARTTLS"] {
			s.close()
			result := failure("STARTTLS_UNAVAILABLE", false, errors.New("SMTP server does not advertise STARTTLS"))
			return nil, &result
		}
		if _, err = s.command(220, "STARTTLS"); err != nil {
			s.close()
			result := protocolFailure(ctx, "STARTTLS", err, true)
			return nil, &result
		}
		tlsConn := tls.Client(conn, tlsConfig)
		if err = tlsConn.HandshakeContext(ctx); err != nil {
			s.close()
			result := networkFailure(ctx, err, true)
			return nil, &result
		}
		s.replace(tlsConn)
		if result := s.ehlo(); result != nil {
			s.close()
			return nil, result
		}
	}
	return s, nil
}

func newSession(ctx context.Context, conn net.Conn) *session {
	s := &session{ctx: ctx, conn: conn, text: textproto.NewConn(conn), done: make(chan struct{}), stopOnce: make(chan struct{}, 1)}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-s.done:
		}
	}()
	return s
}

func (s *session) replace(conn net.Conn) {
	s.conn = conn
	s.text = textproto.NewConn(conn)
	if deadline, ok := s.ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
}

func (s *session) close() {
	select {
	case s.stopOnce <- struct{}{}:
		close(s.done)
	default:
	}
	_ = s.text.Close()
}

func (s *session) command(expect int, format string, args ...any) (string, error) {
	id, err := s.text.Cmd(format, args...)
	if err != nil {
		return "", err
	}
	s.text.StartResponse(id)
	defer s.text.EndResponse(id)
	_, message, err := s.text.ReadResponse(expect)
	return message, err
}

func (s *session) ehlo() *providers.SendResult {
	response, err := s.command(250, "EHLO notifyrelay.local")
	if err != nil {
		result := protocolFailure(s.ctx, "EHLO", err, true)
		return &result
	}
	s.capabilities = map[string]bool{}
	for _, line := range strings.Split(response, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name := strings.ToUpper(fields[0])
		s.capabilities[name] = true
		if name == "AUTH" {
			for _, mechanism := range fields[1:] {
				s.capabilities["AUTH "+strings.ToUpper(mechanism)] = true
			}
		} else if strings.HasPrefix(name, "AUTH=") {
			s.capabilities["AUTH "+strings.TrimPrefix(name, "AUTH=")] = true
			for _, mechanism := range fields[1:] {
				s.capabilities["AUTH "+strings.ToUpper(mechanism)] = true
			}
		}
	}
	return nil
}

func (s *session) authenticate(username, password string) *providers.SendResult {
	var err error
	switch {
	case s.capabilities["AUTH PLAIN"]:
		credential := base64.StdEncoding.EncodeToString([]byte("\x00" + username + "\x00" + password))
		_, err = s.command(235, "AUTH PLAIN %s", credential)
	case s.capabilities["AUTH LOGIN"]:
		if _, err = s.command(334, "AUTH LOGIN"); err == nil {
			_, err = s.command(334, "%s", base64.StdEncoding.EncodeToString([]byte(username)))
		}
		if err == nil {
			_, err = s.command(235, "%s", base64.StdEncoding.EncodeToString([]byte(password)))
		}
	default:
		result := failure("AUTH_UNAVAILABLE", false, errors.New("SMTP server does not advertise a supported authentication mechanism"))
		return &result
	}
	if err != nil {
		result := authFailure(s.ctx, err)
		return &result
	}
	return nil
}

func (s *session) send(cfg config, message []byte) *providers.SendResult {
	from, _ := strictAddress(cfg.FromAddress)
	if _, err := s.command(250, "MAIL FROM:<%s>", from); err != nil {
		result := protocolFailure(s.ctx, "MAIL", err, true)
		return &result
	}
	recipients := envelopeRecipients(cfg)
	for _, recipient := range recipients {
		if _, err := s.command(250, "RCPT TO:<%s>", recipient); err != nil {
			_, _ = s.command(250, "RSET")
			result := protocolFailure(s.ctx, "RCPT", err, true)
			return &result
		}
	}
	if _, err := s.command(354, "DATA"); err != nil {
		_, _ = s.command(250, "RSET")
		result := protocolFailure(s.ctx, "DATA", err, true)
		return &result
	}
	writer := s.text.DotWriter()
	_, writeErr := writer.Write(message)
	closeErr := writer.Close()
	if writeErr != nil || closeErr != nil {
		result := networkFailure(s.ctx, firstError(writeErr, closeErr), false)
		result.ProviderCode = "DATA_WRITE_FAILED"
		return &result
	}
	if _, _, err := s.text.ReadResponse(250); err != nil {
		result := protocolFailure(s.ctx, "DATA", err, true)
		return &result
	}
	return nil
}

func (s *session) quit() error {
	_, err := s.command(221, "QUIT")
	return err
}

func buildMessage(cfg config, item payload) ([]byte, error) {
	fromAddress, _ := strictAddress(cfg.FromAddress)
	from := (&mail.Address{Name: cfg.FromName, Address: fromAddress}).String()
	var message bytes.Buffer
	writeHeader(&message, "Date", item.Date)
	writeHeader(&message, "Message-ID", item.MessageID)
	writeHeader(&message, "From", from)
	writeAddressHeader(&message, "To", cfg.To)
	if len(cfg.CC) > 0 {
		writeAddressHeader(&message, "Cc", cfg.CC)
	}
	if cfg.ReplyTo != "" {
		writeHeader(&message, "Reply-To", cfg.ReplyTo)
	}
	writeFoldedHeader(&message, "Subject", encodeHeader(item.Subject))
	writeHeader(&message, "MIME-Version", "1.0")
	if item.HTML == "" {
		writeHeader(&message, "Content-Type", `text/plain; charset="UTF-8"`)
		writeHeader(&message, "Content-Transfer-Encoding", "quoted-printable")
		message.WriteString("\r\n")
		if err := writeQuotedPrintable(&message, item.Text); err != nil {
			return nil, err
		}
		return message.Bytes(), nil
	}
	writeHeader(&message, "Content-Type", `multipart/alternative; boundary="`+item.Boundary+`"`)
	message.WriteString("\r\n")
	if err := writeMIMEPart(&message, item.Boundary, "text/plain", item.Text); err != nil {
		return nil, err
	}
	if err := writeMIMEPart(&message, item.Boundary, "text/html", item.HTML); err != nil {
		return nil, err
	}
	message.WriteString("--" + item.Boundary + "--\r\n")
	return message.Bytes(), nil
}

func writeMIMEPart(message *bytes.Buffer, boundary, contentType, body string) error {
	message.WriteString("--" + boundary + "\r\n")
	writeHeader(message, "Content-Type", contentType+`; charset="UTF-8"`)
	writeHeader(message, "Content-Transfer-Encoding", "quoted-printable")
	message.WriteString("\r\n")
	if err := writeQuotedPrintable(message, body); err != nil {
		return err
	}
	message.WriteString("\r\n")
	return nil
}

func writeQuotedPrintable(target io.Writer, body string) error {
	writer := quotedprintable.NewWriter(target)
	if _, err := io.WriteString(writer, normalizeCRLF(body)); err != nil {
		return err
	}
	return writer.Close()
}

func writeHeader(target *bytes.Buffer, name, value string) {
	target.WriteString(name + ": " + value + "\r\n")
}

func writeAddressHeader(target *bytes.Buffer, name string, addresses []string) {
	line := name + ":"
	for index, address := range addresses {
		piece := address
		if index < len(addresses)-1 {
			piece += ","
		}
		if len(line)+1+len(piece) > 78 {
			target.WriteString(line + "\r\n")
			line = "\t" + piece
		} else {
			line += " " + piece
		}
	}
	target.WriteString(line + "\r\n")
}

func writeFoldedHeader(target *bytes.Buffer, name, value string) {
	line := name + ":"
	for _, word := range strings.Fields(value) {
		if len(line)+1+len(word) > 78 {
			target.WriteString(line + "\r\n")
			line = "\t" + word
		} else {
			line += " " + word
		}
	}
	target.WriteString(line + "\r\n")
}

func encodeHeader(value string) string {
	if isASCII(value) {
		return value
	}
	return mime.QEncoding.Encode("UTF-8", value)
}

func decode(values map[string]any) (config, error) {
	port, ok := integer(values["port"])
	if !ok {
		return config{}, errors.New("invalid port")
	}
	return config{
		Host: text(values, "host"), Port: port, Security: text(values, "security"),
		Username: text(values, "username"), Password: text(values, "password"),
		FromAddress: text(values, "from_address"), FromName: text(values, "from_name"),
		To: stringsValue(values["to"]), CC: stringsValue(values["cc"]), BCC: stringsValue(values["bcc"]),
		ReplyTo: text(values, "reply_to"), SubjectPrefix: text(values, "subject_prefix"), SendHTML: boolean(values, "send_html"),
	}, nil
}

func decodePayload(value any) (payload, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return payload{}, err
	}
	var item payload
	err = json.Unmarshal(raw, &item)
	return item, err
}

func validatePayload(item payload) error {
	if invalidHeaderValue(item.Subject) || invalidHeaderControl(item.Subject) || len(item.Subject) > MaxSubjectBytes || invalidHeaderValue(item.MessageID) || invalidHeaderValue(item.Date) || len(item.Text) > MaxBodyBytes || len(item.HTML) > MaxBodyBytes {
		return errors.New("invalid payload")
	}
	if _, err := mail.ParseDate(item.Date); err != nil {
		return err
	}
	if !strings.HasPrefix(item.MessageID, "<") || !strings.HasSuffix(item.MessageID, ">") || !strings.Contains(item.MessageID, "@") {
		return errors.New("invalid message id")
	}
	if item.HTML != "" && (!validToken(strings.TrimPrefix(item.Boundary, "notifyrelay-")) || !strings.HasPrefix(item.Boundary, "notifyrelay-") || len(item.Boundary) > 70) {
		return errors.New("invalid boundary")
	}
	raw, err := json.Marshal(item)
	if err != nil || len(raw) > MaxPayloadBytes {
		return errors.New("payload exceeds limit")
	}
	return nil
}

func strictAddress(value string) (string, error) {
	if value == "" || len(value) > 254 || !isASCII(value) || strings.TrimSpace(value) != value || invalidHeaderValue(value) {
		return "", errors.New("invalid address")
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Name != "" || parsed.Address != value || !strings.Contains(parsed.Address, "@") {
		return "", errors.New("invalid address")
	}
	return parsed.Address, nil
}

func envelopeRecipients(cfg config) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, group := range [][]string{cfg.To, cfg.CC, cfg.BCC} {
		for _, value := range group {
			address, _ := strictAddress(value)
			key := strings.ToLower(address)
			if address != "" && !seen[key] {
				seen[key] = true
				result = append(result, address)
			}
		}
	}
	return result
}

func sessionContextError(ctx context.Context, err error) error {
	if cause := ctx.Err(); cause != nil {
		return cause
	}
	// 连接和上下文共用截止时间，网络轮询器可能先于上下文定时器报告超时。
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return nil
}

func protocolFailure(ctx context.Context, phase string, err error, retry4xx bool) providers.SendResult {
	if cause := sessionContextError(ctx, err); cause != nil {
		return contextFailure(cause)
	}
	var smtpErr *textproto.Error
	if errors.As(err, &smtpErr) {
		retryable := retry4xx && smtpErr.Code >= 400 && smtpErr.Code < 500
		class := "ERROR"
		if smtpErr.Code >= 400 && smtpErr.Code < 500 {
			class = "4XX"
		} else if smtpErr.Code >= 500 && smtpErr.Code < 600 {
			class = "5XX"
		}
		return providers.SendResult{Retryable: retryable, HTTPStatus: smtpErr.Code, ProviderCode: "SMTP_" + phase + "_" + class, Err: errors.New("SMTP server rejected the " + strings.ToLower(phase) + " stage")}
	}
	return providers.SendResult{Retryable: true, ProviderCode: "SMTP_" + phase + "_IO_ERROR", Err: errors.New("SMTP session ended during the " + strings.ToLower(phase) + " stage")}
}

func authFailure(ctx context.Context, err error) providers.SendResult {
	result := protocolFailure(ctx, "AUTH", err, true)
	if ctx.Err() != nil {
		return result
	}
	if result.HTTPStatus >= 400 && result.HTTPStatus < 500 {
		result.ProviderCode = "AUTH_TEMPORARY"
		result.Retryable = true
	} else if result.HTTPStatus >= 500 && result.HTTPStatus < 600 {
		result.ProviderCode = "AUTH_FAILED"
		result.Retryable = false
	}
	return result
}

func networkFailure(ctx context.Context, err error, tlsPhase bool) providers.SendResult {
	if cause := sessionContextError(ctx, err); cause != nil {
		return contextFailure(cause)
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return failure("SMTP_DNS_ERROR", true, errors.New("SMTP DNS lookup failed"))
	}
	var unknownAuthority x509.UnknownAuthorityError
	var hostnameError x509.HostnameError
	var certificateError x509.CertificateInvalidError
	if errors.As(err, &unknownAuthority) || errors.As(err, &hostnameError) || errors.As(err, &certificateError) {
		return failure("SMTP_TLS_VERIFY_FAILED", false, errors.New("SMTP TLS certificate verification failed"))
	}
	if tlsPhase {
		return failure("SMTP_TLS_HANDSHAKE_FAILED", true, errors.New("SMTP TLS handshake failed"))
	}
	return failure("SMTP_CONNECT_FAILED", true, errors.New("SMTP connection failed"))
}

func contextFailure(err error) providers.SendResult {
	code := "CONTEXT_CANCELED"
	if errors.Is(err, context.DeadlineExceeded) {
		code = "TIMEOUT"
	}
	return failure(code, true, err)
}

func failure(code string, retryable bool, err error) providers.SendResult {
	return providers.SendResult{ProviderCode: code, Retryable: retryable, Err: err}
}

func invalidHeaderValue(value string) bool { return strings.ContainsAny(value, "\r\n\x00") }
func invalidHeaderControl(value string) bool {
	for _, r := range value {
		if r < 32 || r == 127 {
			return true
		}
	}
	return false
}
func validHost(value string) bool {
	return value != "" && len(value) <= 253 && isASCII(value) && strings.TrimSpace(value) == value && !invalidHeaderValue(value) && !strings.ContainsAny(value, " /:@[]")
}
func text(values map[string]any, key string) string {
	value, _ := values[key].(string)
	return value
}
func boolean(values map[string]any, key string) bool {
	value, _ := values[key].(bool)
	return value
}
func stringsValue(value any) []string {
	if result, ok := value.([]string); ok {
		return result
	}
	raw, _ := value.([]any)
	result := make([]string, 0, len(raw))
	for _, item := range raw {
		if value, ok := item.(string); ok {
			result = append(result, value)
		}
	}
	return result
}
func integer(value any) (int, bool) {
	switch number := value.(type) {
	case int:
		return number, true
	case float64:
		return int(number), number == float64(int(number))
	case json.Number:
		parsed, err := number.Int64()
		return int(parsed), err == nil
	}
	return 0, false
}
func normalizeCRLF(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	return strings.ReplaceAll(value, "\n", "\r\n")
}
func htmlToText(value string) string {
	tokenizer := xhtml.NewTokenizer(strings.NewReader(value))
	var result strings.Builder
	skip := 0
	for {
		typeOfToken := tokenizer.Next()
		if typeOfToken == xhtml.ErrorToken {
			break
		}
		token := tokenizer.Token()
		switch typeOfToken {
		case xhtml.StartTagToken:
			if token.Data == "script" || token.Data == "style" {
				skip++
			} else if skip == 0 && (token.Data == "br" || token.Data == "p" || token.Data == "div" || token.Data == "li") {
				result.WriteByte('\n')
			}
		case xhtml.EndTagToken:
			if token.Data == "script" || token.Data == "style" {
				if skip > 0 {
					skip--
				}
			} else if skip == 0 && (token.Data == "p" || token.Data == "div" || token.Data == "li") {
				result.WriteByte('\n')
			}
		case xhtml.TextToken:
			if skip == 0 {
				result.WriteString(token.Data)
			}
		}
	}
	lines := strings.Split(strings.ReplaceAll(result.String(), "\r", ""), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			cleaned = append(cleaned, line)
		}
	}
	return strings.Join(cleaned, "\n")
}
func isASCII(value string) bool {
	for _, r := range value {
		if r > 127 {
			return false
		}
	}
	return true
}
func validToken(value string) bool {
	if value == "" || len(value) > 128 || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
func randomID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}
func firstError(left, right error) error {
	if left != nil {
		return left
	}
	return right
}
