package push

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
)

var ErrState = errors.New("device state conflict")
var encoding = base64.RawURLEncoding

type Pairing struct {
	Version int `json:"version"`
	Routes
	DeviceID   string `json:"device_id"`
	Secret     string `json:"secret"`
	Expires    int64  `json:"expires_at"`
	ServerSPKI string `json:"server_spki_sha256"`
}

type lineStats struct {
	device, last string
	switches     uint64
}

type Status struct {
	Distributed    bool              `json:"distributed,omitempty"`
	AgentID        string            `json:"agent_id,omitempty"`
	ChannelID      string            `json:"channel_id"`
	ChannelName    string            `json:"channel_name"`
	ChannelEnabled bool              `json:"channel_enabled"`
	Connected      int64             `json:"last_connected"`
	Offline        int64             `json:"last_offline"`
	LastTransport  string            `json:"last_transport,omitempty"`
	Events         []ConnectionEvent `json:"events,omitempty"`
	Transport      string            `json:"transport,omitempty"`
	InnerTLS       bool              `json:"inner_tls"`
	Switches       uint64            `json:"transport_switches"`
	Enabled        bool              `json:"enabled"`
	Paired         bool              `json:"paired"`
	Online         bool              `json:"online"`
	Name           string            `json:"name"`
	OS             string            `json:"os"`
	Version        string            `json:"version"`
	Network        string            `json:"network"`
	Heartbeat      int64             `json:"heartbeat_seconds"`
	Last           int64             `json:"last_activity"`
	Pending        int               `json:"pending"`
	TLSVersion     string            `json:"tls_version,omitempty"`
	PairUntil      int64             `json:"pair_until"`
}

func (s *Service) Status(ctx context.Context, channel string) (Status, error) {
	if channel == "" {
		return Status{}, ErrState
	}
	devices, err := s.devices(ctx, channel)
	if err != nil {
		return Status{}, err
	}
	if len(devices) == 0 {
		return Status{}, ErrState
	}
	return devices[0], nil
}

func (s *Service) Devices(ctx context.Context) ([]Status, error) { return s.devices(ctx, "") }

func (s *Service) devices(ctx context.Context, channel string) ([]Status, error) {
	enabled := s.Enabled()
	// 列表用同一个 SQLite 快照，待收取数只扫描该设备的未确认索引。
	query := `SELECT c.id,c.name,c.enabled,coalesce(p.id,''),p.paired_at_ms IS NOT NULL,
        coalesce(p.name,''),coalesce(p.os,''),coalesce(p.version,''),coalesce(p.pair_until_ms,0),
        coalesce(p.last_connected_ms,0),coalesce(p.last_activity_ms,0),coalesce(p.last_offline_ms,0),
        coalesce(p.last_transport,''),coalesce(p.last_network,''),
        (SELECT count(*) FROM push_inbox WHERE device_id=p.id AND cancelled=0 AND ack_ms IS NULL AND expires_ms>?)
        FROM channels c LEFT JOIN push_devices p ON p.channel_id=c.id
        WHERE c.provider_type='notifyrelay' AND c.archived_at_ms IS NULL`
	args := []any{time.Now().UnixMilli()}
	if channel != "" {
		query += " AND c.id=?"
		args = append(args, channel)
	}
	rows, err := s.db.Read.QueryContext(ctx, query+" ORDER BY c.created_at_ms DESC,c.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Status{}
	for rows.Next() {
		st := Status{Enabled: enabled, Distributed: s.master}
		var id string
		if err := rows.Scan(&st.ChannelID, &st.ChannelName, &st.ChannelEnabled, &id, &st.Paired, &st.Name, &st.OS, &st.Version, &st.PairUntil, &st.Connected, &st.Last, &st.Offline, &st.LastTransport, &st.Network, &st.Pending); err != nil {
			return nil, err
		}
		s.overlay(&st, id)
		if channel != "" && id != "" {
			st.Events = s.events.forDevice(id)
		}
		result = append(result, st)
	}
	return result, rows.Err()
}

func (s *Service) overlay(st *Status, id string) {
	channel := st.ChannelID
	s.mu.RLock()
	stats := s.lines[channel]
	c := s.live[channel]
	s.mu.RUnlock()
	if stats.device == id {
		st.Switches = stats.switches
	}
	if c != nil && c.device == id && c.connected.Load() != 0 {
		st.Connected = c.connected.Load()
		st.LastTransport = c.transport
		st.Transport, st.InnerTLS = c.transport, c.innerTLS
		st.Online = true
		st.AgentID = c.agentID
		st.TLSVersion = c.tlsVersion
		st.Last = c.last.Load()
		st.Network = c.auth.Network
		st.Name, st.OS, st.Version = c.auth.Name, c.auth.Os, c.auth.Version
		st.Heartbeat = c.heartbeat.Load()
	}
}

func audit(ctx context.Context, tx *sql.Tx, channel, action string, actor channels.Actor) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,created_at_ms) VALUES(lower(hex(randomblob(16))),'admin',?,?,'channel',?,?,?,?)`, actor.ID, "push."+action, channel, actor.RequestID, actor.IPAddress, time.Now().UnixMilli())
	return err
}

func (s *Service) seal(id string, key []byte) (secrets.Ciphertext, error) {
	return s.secrets.Encrypt(map[string]string{"key": encoding.EncodeToString(key)}, []byte("notifyrelay:push:"+id))
}

func (s *Service) Pair(ctx context.Context, channel string, actor channels.Actor) (Pairing, error) {
	// 签发二维码与切换地址互斥，不能在关闭后发出仍指向旧地址的配对码。
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	if !s.cfg.Enabled {
		return Pairing{}, ErrState
	}
	seed := make([]byte, 32)
	rand.Read(seed)
	id := rand.Text()
	pin, expiry := s.TLSIdentity()
	if !s.master && (pin == "" || expiry <= time.Now().UnixMilli()) {
		return Pairing{}, ErrState
	}
	p := Pairing{Version: 3, Routes: s.routes.public(), DeviceID: id, Secret: encoding.EncodeToString(seed), Expires: time.Now().Add(5 * time.Minute).UnixMilli(), ServerSPKI: pin}
	if s.master {
		p.Version = 4
		p.Routes = Routes{}
	}
	sealed, err := s.seal(id, seed)
	if err != nil {
		return Pairing{}, err
	}
	err = storage.WithTx(ctx, s.db.Write, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `INSERT INTO push_devices(id,channel_id,cipher_version,nonce,ciphertext,pair_until_ms)
   SELECT ?,id,?,?,?,? FROM channels WHERE id=? AND provider_type='notifyrelay' AND archived_at_ms IS NULL
   ON CONFLICT(channel_id) DO UPDATE SET id=excluded.id,cipher_version=excluded.cipher_version,nonce=excluded.nonce,ciphertext=excluded.ciphertext,pair_until_ms=excluded.pair_until_ms
   WHERE push_devices.paired_at_ms IS NULL`, id, sealed.Version, sealed.Nonce, sealed.Ciphertext, p.Expires, channel)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return ErrState
		}
		return audit(ctx, tx, channel, "pair", actor)
	})
	if err != nil {
		return Pairing{}, err
	}
	return p, nil
}

type RouteUpdate struct {
	Version int    `json:"version"`
	Kind    string `json:"kind"`
	Payload string `json:"payload"`
	MAC     string `json:"mac"`
	Expires int64  `json:"expires_at"`
}

type routePayload struct {
	Routes
	DeviceID   string `json:"device_id"`
	ServerSPKI string `json:"server_spki_sha256"`
	Issued     int64  `json:"issued_at"`
	Expires    int64  `json:"expires_at"`
}

// 在原始 JSON 字节上认证，手机无需重建字段顺序和转义方式。
func routeMAC(key, payload []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("NRP/2 routes\x00"))
	mac.Write(payload)
	return mac.Sum(nil)
}

func (s *Service) UpdateCode(ctx context.Context, channel string, actor channels.Actor) (RouteUpdate, error) {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	pin, expiry := s.TLSIdentity()
	if !s.cfg.Enabled || pin == "" || expiry <= time.Now().UnixMilli() {
		return RouteUpdate{}, ErrState
	}
	var id string
	err := s.db.Read.QueryRowContext(ctx, `SELECT p.id FROM push_devices p JOIN channels c ON c.id=p.channel_id
 WHERE p.channel_id=? AND c.archived_at_ms IS NULL AND p.paired_at_ms IS NOT NULL`, channel).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return RouteUpdate{}, ErrState
	}
	if err != nil {
		return RouteUpdate{}, err
	}
	_, key, err := s.credential(ctx, &pb.Hello{DeviceId: id})
	if errors.Is(err, sql.ErrNoRows) {
		return RouteUpdate{}, ErrState
	}
	if err != nil {
		return RouteUpdate{}, err
	}
	now := time.Now()
	expires := now.Add(5 * time.Minute).UnixMilli()
	raw, err := json.Marshal(routePayload{s.routes.public(), id, pin, now.UnixMilli(), expires})
	if err != nil {
		return RouteUpdate{}, err
	}
	if err = storage.WithTx(ctx, s.db.Write, func(tx *sql.Tx) error { return audit(ctx, tx, channel, "routes", actor) }); err != nil {
		return RouteUpdate{}, err
	}
	return RouteUpdate{3, "routes", encoding.EncodeToString(raw), encoding.EncodeToString(routeMAC(key, raw)), expires}, nil
}

func (s *Service) Manage(ctx context.Context, channel, action string, actor channels.Actor) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	err := storage.WithTx(ctx, s.db.Write, func(tx *sql.Tx) error {
		var query string
		switch action {
		case "cancel":
			query = "DELETE FROM push_devices WHERE channel_id=? AND pair_until_ms IS NOT NULL"
		case "disconnect":
			if s.find(channel) == nil {
				return ErrState
			}
			return audit(ctx, tx, channel, action, actor)
		default:
			return ErrState
		}
		res, err := tx.ExecContext(ctx, query, channel)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrState
		}
		return audit(ctx, tx, channel, action, actor)
	})
	if err == nil && action != "cancel" {
		s.drop(channel, action)
	}
	return err
}

func (s *Service) credential(ctx context.Context, h *pb.Hello) (string, []byte, error) {
	var channel string
	var sealed secrets.Ciphertext
	var until sql.NullInt64
	err := s.db.Read.QueryRowContext(ctx, `SELECT channel_id,cipher_version,nonce,ciphertext,pair_until_ms FROM push_devices WHERE id=?`, h.DeviceId).Scan(&channel, &sealed.Version, &sealed.Nonce, &sealed.Ciphertext, &until)
	if err != nil {
		return "", nil, err
	}
	if (until.Valid && (until.Int64 <= time.Now().UnixMilli() || len(h.PairingSalt) != 32)) || (!until.Valid && len(h.PairingSalt) > 0) {
		return "", nil, ErrState
	}
	values, err := s.secrets.Decrypt(sealed, []byte("notifyrelay:push:"+h.DeviceId))
	if err != nil {
		return "", nil, err
	}
	key, err := encoding.DecodeString(values["key"])
	if err != nil || len(key) != 32 {
		return "", nil, ErrState
	}
	if until.Valid {
		key = wire.DeviceKey(key, h.PairingSalt)
	}
	return channel, key, nil
}

// 挑战期间允许管理员撤销或重发二维码，认证通过后再原子检查一次当前绑定。
func (s *Service) activate(ctx context.Context, c *session, key []byte, pair bool) error {
	if pair {
		sealed, err := s.seal(c.device, key)
		if err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		result, err := s.db.Write.ExecContext(ctx, `UPDATE push_devices SET paired_at_ms=?,pair_until_ms=NULL,cipher_version=?,nonce=?,ciphertext=?,name=?,os=?,version=? WHERE id=? AND pair_until_ms>?`, now, sealed.Version, sealed.Nonce, sealed.Ciphertext, c.auth.Name, c.auth.Os, c.auth.Version, c.device, now)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return ErrState
		}
	} else {
		var found int
		if err := s.db.Read.QueryRowContext(ctx, "SELECT 1 FROM push_devices WHERE id=? AND paired_at_ms IS NOT NULL", c.device).Scan(&found); err != nil {
			return err
		}
	}
	return nil
}
