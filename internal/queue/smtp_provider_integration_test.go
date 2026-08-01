package queue_test

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/ids"
	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/providers/builtin"
	providerSMTP "github.com/yourname/notifyrelay/internal/providers/smtp"
	"github.com/yourname/notifyrelay/internal/queue"
	"github.com/yourname/notifyrelay/internal/secrets"
	"github.com/yourname/notifyrelay/internal/storage/sqlite"
)

func TestSMTPProviderMovesPendingThroughQueueOutcomes(t *testing.T) {
	for _, outcome := range []string{"success", "retry", "dead"} {
		t.Run(outcome, func(t *testing.T) {
			password := "stage9c-password-" + outcome
			server := newQueueSMTPServer(t, outcome, password)
			db := openQueueDB(t)
			secretManager, err := secrets.NewManager(make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			registered, _ := builtin.MustRegistry().Provider("smtp")
			registry := providers.NewRegistry()
			if err := registry.Register(providerSMTP.New(registered.Definition(), providerSMTP.Options{RootCAs: server.roots})); err != nil {
				t.Fatal(err)
			}
			seedSMTPQueue(t, db, secretManager, server.port, password)
			var logs bytes.Buffer
			manager := queue.NewManager(sqlite.QueueStore{DB: db}, registry, secretManager, clock.System{}, ids.NewULIDGenerator(), slog.New(slog.NewTextHandler(&logs, nil)), func(delay time.Duration) time.Duration { return delay })
			startManager(t, manager)
			want := map[string]string{"success": "succeeded", "retry": "retry", "dead": "dead"}[outcome]
			waitStatus(t, db, "delivery", want)
			if calls := server.calls.Load(); calls != 1 {
				t.Fatalf("SMTP calls=%d, want 1", calls)
			}
			var errorMessage, excerpt string
			if err := db.Read.QueryRow(`SELECT coalesce(error_message,''),coalesce(response_excerpt,'') FROM delivery_attempts WHERE delivery_id='delivery'`).Scan(&errorMessage, &excerpt); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(errorMessage, password) || strings.Contains(excerpt, password) || strings.Contains(logs.String(), password) {
				t.Fatalf("SMTP password leaked: error=%q excerpt=%q logs=%q", errorMessage, excerpt, logs.String())
			}
			var databaseText string
			if err := db.Read.QueryRow(`SELECT group_concat(value,' ') FROM (SELECT config_json AS value FROM channels UNION ALL SELECT rendered_payload_json FROM deliveries UNION ALL SELECT coalesce(error_message,'') FROM delivery_attempts UNION ALL SELECT coalesce(response_excerpt,'') FROM delivery_attempts)`).Scan(&databaseText); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(databaseText, password) {
				t.Fatal("SMTP password leaked into public database fields")
			}
		})
	}
}

type queueSMTPServer struct {
	listener net.Listener
	roots    *x509.CertPool
	config   *tls.Config
	outcome  string
	password string
	port     int
	calls    atomic.Int32
	wg       sync.WaitGroup
}

func newQueueSMTPServer(t *testing.T, outcome, password string) *queueSMTPServer {
	t.Helper()
	config, roots := queueTLSMaterial(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	server := &queueSMTPServer{listener: listener, roots: roots, config: config, outcome: outcome, password: password, port: port}
	server.wg.Add(1)
	go server.serve()
	t.Cleanup(func() {
		_ = listener.Close()
		server.wg.Wait()
	})
	return server
}

func (s *queueSMTPServer) serve() {
	defer s.wg.Done()
	for {
		raw, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.calls.Add(1)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(raw)
		}()
	}
}

func (s *queueSMTPServer) handle(raw net.Conn) {
	defer raw.Close()
	tlsConn := tls.Server(raw, s.config)
	if tlsConn.Handshake() != nil {
		return
	}
	reader := textproto.NewReader(bufio.NewReader(tlsConn))
	writer := bufio.NewWriter(tlsConn)
	queueSMTPWrite(writer, "220 local.test ESMTP")
	for {
		line, err := reader.ReadLine()
		if err != nil {
			return
		}
		command := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		switch command {
		case "EHLO":
			queueSMTPWrite(writer, "250-local.test\r\n250-AUTH PLAIN\r\n250 SIZE 10485760")
		case "AUTH":
			parts := strings.Fields(line)
			decoded := []byte{}
			if len(parts) == 3 {
				decoded, _ = base64.StdEncoding.DecodeString(parts[2])
			}
			if string(decoded) != "\x00relay\x00"+s.password {
				queueSMTPWrite(writer, "535 authentication failed")
			} else {
				queueSMTPWrite(writer, "235 authenticated")
			}
		case "MAIL":
			queueSMTPWrite(writer, "250 ok")
		case "RCPT":
			if s.outcome == "retry" {
				queueSMTPWrite(writer, "450 temporary "+s.password)
			} else if s.outcome == "dead" {
				queueSMTPWrite(writer, "550 permanent "+s.password)
			} else {
				queueSMTPWrite(writer, "250 ok")
			}
		case "RSET":
			queueSMTPWrite(writer, "250 reset")
		case "DATA":
			queueSMTPWrite(writer, "354 continue")
			if _, err := reader.ReadDotBytes(); err != nil {
				return
			}
			queueSMTPWrite(writer, "250 queued")
		case "QUIT":
			queueSMTPWrite(writer, "221 bye")
			return
		default:
			queueSMTPWrite(writer, "500 unsupported")
		}
	}
}

func queueSMTPWrite(writer *bufio.Writer, value string) {
	_, _ = writer.WriteString(value + "\r\n")
	_ = writer.Flush()
}

func seedSMTPQueue(t *testing.T, db *sqlite.Database, manager *secrets.Manager, port int, password string) {
	t.Helper()
	now := time.Now()
	public := map[string]any{"host": "localhost", "port": port, "security": "tls", "username": "relay", "from_address": "relay@example.com", "from_name": "NotifyRelay", "to": []string{"ops@example.com"}, "cc": []string{}, "bcc": []string{}, "reply_to": "", "subject_prefix": "", "send_html": false}
	configJSON, _ := json.Marshal(public)
	if _, err := db.Write.Exec(`INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms) VALUES('channel','mail','smtp',1,?,100,10,1,1000,3,?,?)`, string(configJSON), now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	encrypted, err := manager.Encrypt(map[string]string{"password": password}, secrets.ChannelAAD("channel", "smtp"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`INSERT INTO channel_secrets(channel_id,cipher_version,nonce,ciphertext,updated_at_ms) VALUES('channel',?,?,?,?)`, encrypted.Version, encrypted.Nonce, encrypted.Ciphertext, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('message','request','body','routed',?,?,?)`, now.UnixMilli(), now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	payload := `{"subject":"Ready","text":"body","message_id":"<fixed@localhost>","date":"Sat, 01 Aug 2026 12:34:56 +0000"}`
	if _, err := db.Write.Exec(`INSERT INTO deliveries(id,message_id,channel_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES('delivery','message','channel','normal','mail','smtp',1,'pending',?,'hash',3,?,?,?)`, payload, now.UnixMilli(), now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
}

func queueTLSMaterial(t *testing.T) (*tls.Config, *x509.CertPool) {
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
	return &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12}, roots
}
