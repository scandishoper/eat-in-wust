package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

// User is an internal identity. Public responses explicitly select safe fields.
type User struct {
	ID            string
	Nickname      string
	AvatarMediaID *string
	Status        string
}

// Identity is returned by WeChat's one-use code exchange; it never leaves the server.
type Identity struct{ OpenID, UnionID string }

var errWeChatInvalid = errors.New("invalid WeChat code")
var errWeChatUnavailable = errors.New("WeChat unavailable")
var bearerPattern = regexp.MustCompile(`^Bearer ([A-Za-z0-9_-]{20,})$`)

func bearerToken(r *http.Request) string {
	m := bearerPattern.FindStringSubmatch(r.Header.Get("Authorization"))
	if m == nil {
		return ""
	}
	return m[1]
}
func tokenDigest(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
func (a *App) authConfigured() bool {
	// The test service can validate short-lived database sessions even without
	// provider credentials. The login endpoint still requires a real exchange.
	return a.weChatConfigured() || (a.Config.Environment == "test" && a.Config.AcceptExistingTestSessions)
}

func (a *App) weChatConfigured() bool {
	return a.ExchangeCode != nil || a.useTestExchange() || (a.Config.WeChatAppID != "" && a.Config.WeChatAppSecret != "")
}

func (a *App) sessionUser(r *http.Request) (*User, error) {
	token := bearerToken(r)
	if token == "" || !a.authConfigured() {
		return nil, nil
	}
	var user User
	err := a.DB.QueryRow(r.Context(), `UPDATE user_sessions s SET last_seen_at=NOW() FROM users u
		WHERE s.user_id=u.id AND s.token_digest=$1 AND s.revoked_at IS NULL AND s.expires_at>NOW()
		RETURNING u.id::text, COALESCE(u.nickname,''),u.avatar_media_id::text,u.status`, tokenDigest(token)).Scan(&user.ID, &user.Nickname, &user.AvatarMediaID, &user.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &user, err
}
func (a *App) requireUser(w http.ResponseWriter, r *http.Request) (*User, bool) {
	user, err := a.sessionUser(r)
	if err != nil {
		panic(err)
	}
	if user == nil {
		writeError(w, r, 401, "AUTH_REQUIRED", "请先登录")
		return nil, false
	}
	if user.Status != "ACTIVE" {
		writeError(w, r, 403, "USER_FORBIDDEN", "当前账号暂时不可用")
		return nil, false
	}
	return user, true
}
func (a *App) requireConfiguredUser(w http.ResponseWriter, r *http.Request) (*User, bool) {
	if !a.authConfigured() {
		writeError(w, r, 503, "AUTH_NOT_CONFIGURED", "微信登录暂未配置")
		return nil, false
	}
	return a.requireUser(w, r)
}
func publicUser(u *User) map[string]any {
	nickname := u.Nickname
	if nickname == "" {
		nickname = "微信用户"
	}
	return map[string]any{"nickname": nickname, "avatarMediaId": u.AvatarMediaID}
}

func (a *App) exchangeWeChat(ctx context.Context, code string) (Identity, error) {
	if a.ExchangeCode != nil {
		return a.ExchangeCode(ctx, code)
	}
	if a.useTestExchange() {
		return exchangeTestCode(ctx, a.Config.TestExchangeSocket, code)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	q := url.Values{"appid": {a.Config.WeChatAppID}, "secret": {a.Config.WeChatAppSecret}, "js_code": {code}, "grant_type": {"authorization_code"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.weixin.qq.com/sns/jscode2session?"+q.Encode(), nil)
	if err != nil {
		return Identity{}, errWeChatUnavailable
	}
	resp, err := a.Client.Do(req)
	if err != nil {
		return Identity{}, errWeChatUnavailable
	}
	defer resp.Body.Close()
	encoded, err := io.ReadAll(io.LimitReader(resp.Body, (64<<10)+1))
	if err != nil || len(encoded) > 64<<10 {
		return Identity{}, errWeChatUnavailable
	}
	var body map[string]any
	// Decode the complete bounded response, matching fetch.json's rejection of
	// trailing values. A valid prefix must not turn a damaged response into login.
	if json.Unmarshal(encoded, &body) != nil {
		return Identity{}, errWeChatUnavailable
	}
	openID, _ := body["openid"].(string)
	unionID, _ := body["unionid"].(string)
	if resp.StatusCode != 200 || openID == "" {
		return Identity{}, errWeChatInvalid
	}
	return Identity{openID, unionID}, nil
}

func (a *App) login(ctx context.Context, identity Identity) (*User, string, time.Time, error) {
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	defer tx.Rollback(ctx)
	// ANCHOR(go-login-identity): Serialize one provider identity across concurrent first logins.
	// The unique constraint remains the final guard; losing requests never leave orphan users.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, a.Config.WeChatAppID+":"+identity.OpenID); err != nil {
		return nil, "", time.Time{}, err
	}
	var u User
	err = tx.QueryRow(ctx, `SELECT u.id::text,COALESCE(u.nickname,''),u.avatar_media_id::text,u.status
		FROM users u JOIN user_identities i ON u.id=i.user_id
		WHERE i.provider='wechat-mini-program' AND i.provider_app_id=$1 AND i.provider_user_id=$2`, a.Config.WeChatAppID, identity.OpenID).Scan(&u.ID, &u.Nickname, &u.AvatarMediaID, &u.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `INSERT INTO users(nickname) VALUES(NULL) RETURNING id::text,COALESCE(nickname,''),avatar_media_id::text,status`).Scan(&u.ID, &u.Nickname, &u.AvatarMediaID, &u.Status)
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO user_identities(user_id,provider,provider_app_id,provider_user_id,union_id) VALUES($1,'wechat-mini-program',$2,$3,NULLIF($4,''))`, u.ID, a.Config.WeChatAppID, identity.OpenID, identity.UnionID)
		}
	}
	if err != nil {
		return nil, "", time.Time{}, err
	}
	if u.Status != "ACTIVE" {
		return nil, "", time.Time{}, errors.New("USER_NOT_ACTIVE")
	}
	token, expires, err := createSession(ctx, tx, u.ID)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	err = tx.Commit(ctx)
	return &u, token, expires, err
}

func createSession(ctx context.Context, tx pgx.Tx, userID string) (string, time.Time, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(secret)
	expires := time.Now().UTC().Add(30 * 24 * time.Hour)
	_, err := tx.Exec(ctx, `INSERT INTO user_sessions(user_id,token_digest,expires_at) VALUES($1,$2,$3)`, userID, tokenDigest(token), expires)
	return token, expires, err
}

func (a *App) registerAuth(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/auth/wechat", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Code string `json:"code"`
		}
		if !decodeBody(w, r, &body) {
			return
		}
		if len(body.Code) == 0 || len(body.Code) > 512 {
			writeError(w, r, 400, "BAD_REQUEST", "Invalid code")
			return
		}
		if !a.weChatConfigured() {
			writeError(w, r, 503, "AUTH_NOT_CONFIGURED", "微信登录暂未配置")
			return
		}
		identity, err := a.exchangeWeChat(r.Context(), body.Code)
		if err != nil {
			if errors.Is(err, errWeChatInvalid) {
				writeError(w, r, 401, "WECHAT_CODE_INVALID", "微信登录凭证无效或已过期")
			} else if errors.Is(err, errTestExchangeBusy) {
				writeError(w, r, 429, "WECHAT_LOGIN_BUSY", "测试登录过于频繁，请稍后重试")
			} else {
				writeError(w, r, 502, "WECHAT_SERVICE_UNAVAILABLE", "微信登录服务暂时不可用")
			}
			return
		}
		u, token, expires, err := a.login(r.Context(), identity)
		if err != nil {
			if err.Error() == "USER_NOT_ACTIVE" {
				writeError(w, r, 403, "USER_NOT_ACTIVE", "当前账号不可用")
				return
			}
			panic(err)
		}
		writeData(w, map[string]any{"token": token, "expiresAt": expires.Format("2006-01-02T15:04:05.000Z"), "user": publicUser(u)})
	})
	mux.HandleFunc("GET /api/v1/me", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if !a.authConfigured() {
			writeError(w, r, 503, "AUTH_NOT_CONFIGURED", "微信登录暂未配置")
			return
		}
		u, err := a.sessionUser(r)
		if err != nil {
			panic(err)
		}
		if u == nil || u.Status != "ACTIVE" {
			writeError(w, r, 401, "UNAUTHORIZED", "登录状态已失效")
			return
		}
		data := publicUser(u)
		writeData(w, data)
	})
	mux.HandleFunc("POST /api/v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if !a.authConfigured() {
			writeError(w, r, 503, "AUTH_NOT_CONFIGURED", "微信登录暂未配置")
			return
		}
		token := bearerToken(r)
		if token == "" {
			writeError(w, r, 401, "UNAUTHORIZED", "登录状态已失效")
			return
		}
		result, err := a.DB.Exec(r.Context(), `UPDATE user_sessions SET revoked_at=NOW() WHERE token_digest=$1 AND revoked_at IS NULL`, tokenDigest(token))
		if err != nil {
			panic(err)
		}
		writeData(w, map[string]any{"loggedOut": result.RowsAffected() > 0})
	})
}
