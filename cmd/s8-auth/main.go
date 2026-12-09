package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cookieName     = "s8rc_session"
	rememberMaxAge = 30 * 24 * 3600 // 30 days
	sessionMaxAge  = 24 * 3600      // 24 hours
	maxFailCount   = 10
	failWindow     = 5 * time.Minute
)

type config struct {
	listenAddr   string
	user         string
	pass         string
	title        string
	frpPort      string
	adbSerial    string
	proxyIP      string
	proxyLabel   string
	secureCookie bool
	secret       []byte
}

type rateLimiter struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{attempts: make(map[string][]time.Time)}
}

func (rl *rateLimiter) isBlocked(ip string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-failWindow)
	list := rl.attempts[ip]
	kept := list[:0]
	for _, t := range list {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(rl.attempts, ip)
		return false
	}
	rl.attempts[ip] = kept
	return len(kept) >= maxFailCount
}

func (rl *rateLimiter) recordFail(ip string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.attempts[ip] = append(rl.attempts[ip], time.Now())
}

func (rl *rateLimiter) clear(ip string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	delete(rl.attempts, ip)
}

func clientIP(r *http.Request) string {
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
		return cf
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if idx := strings.IndexByte(xff, ','); idx > 0 {
			return strings.TrimSpace(xff[:idx])
		}
		return xff
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	return r.RemoteAddr
}

func constEq(a, b string) bool {
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func (c *config) signToken(user string, exp int64) string {
	payload := fmt.Sprintf("%s|%d", user, exp)
	mac := hmac.New(sha256.New, c.secret)
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	raw := payload + "|" + sig
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func (c *config) verifyToken(tok string) bool {
	rawBytes, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		return false
	}
	parts := strings.Split(string(rawBytes), "|")
	if len(parts) != 3 {
		return false
	}
	user, expStr, gotSig := parts[0], parts[1], parts[2]
	if !constEq(user, c.user) {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	payload := user + "|" + expStr
	mac := hmac.New(sha256.New, c.secret)
	mac.Write([]byte(payload))
	wantSig := hex.EncodeToString(mac.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(gotSig), []byte(wantSig)) == 1
}

func (c *config) verifyRequest(r *http.Request) bool {
	if ck, err := r.Cookie(cookieName); err == nil && c.verifyToken(ck.Value) {
		return true
	}
	return false
}

func sanitizeNext(next string) string {
	next = strings.TrimSpace(next)
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return "/"
	}
	if strings.HasPrefix(next, "/_s8auth") {
		return "/"
	}
	if u, err := url.Parse(next); err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return next
}

type pageData struct {
	Title    string
	Next     string
	Username string
	Error    string
	Info     string
}

var loginTpl = template.Must(template.New("login").Parse(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, maximum-scale=1, viewport-fit=cover">
<meta name="color-scheme" content="dark">
<title>{{.Title}} · 登录</title>
<style>
  :root {
    --bg: #0b1020;
    --card: rgba(19, 27, 48, 0.88);
    --border: rgba(148, 163, 184, 0.18);
    --text: #f1f5f9;
    --muted: #94a3b8;
    --accent: #3b82f6;
    --danger-bg: rgba(239, 68, 68, 0.14);
    --danger-border: rgba(248, 113, 113, 0.4);
    --danger-text: #fca5a5;
    --ok-bg: rgba(16, 185, 129, 0.14);
    --ok-border: rgba(52, 211, 153, 0.4);
    --ok-text: #6ee7b7;
  }
  * { box-sizing: border-box; -webkit-tap-highlight-color: transparent; }
  html, body {
    margin: 0;
    min-height: 100%;
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif;
    background: radial-gradient(circle at 20% 15%, #172554 0%, var(--bg) 55%), var(--bg);
    color: var(--text);
  }
  body {
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 20px;
    min-height: 100dvh;
  }
  .card {
    width: 100%;
    max-width: 390px;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 20px;
    padding: 28px 24px 24px;
    box-shadow: 0 24px 60px rgba(0, 0, 0, 0.45);
    backdrop-filter: blur(16px);
    -webkit-backdrop-filter: blur(16px);
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 22px;
  }
  .logo {
    width: 44px;
    height: 44px;
    border-radius: 13px;
    background: linear-gradient(135deg, #3b82f6, #6366f1);
    display: flex;
    align-items: center;
    justify-content: center;
    font-weight: 700;
    font-size: 18px;
    letter-spacing: 0.5px;
    color: #fff;
    box-shadow: 0 8px 20px rgba(59, 130, 246, 0.35);
    flex-shrink: 0;
  }
  h1 { margin: 0; font-size: 20px; font-weight: 650; line-height: 1.25; }
  .sub { margin: 3px 0 0; font-size: 13px; color: var(--muted); }
  .alert {
    padding: 10px 13px;
    border-radius: 11px;
    font-size: 13px;
    line-height: 1.45;
    margin-bottom: 16px;
  }
  .alert-err { background: var(--danger-bg); border: 1px solid var(--danger-border); color: var(--danger-text); }
  .alert-ok { background: var(--ok-bg); border: 1px solid var(--ok-border); color: var(--ok-text); }
  .field { margin-bottom: 15px; }
  label.lbl { display: block; font-size: 13px; color: #cbd5e1; margin-bottom: 6px; font-weight: 500; }
  .input-wrap { position: relative; }
  input[type="text"], input[type="password"] {
    width: 100%;
    height: 48px;
    padding: 0 14px;
    border-radius: 12px;
    border: 1px solid rgba(148, 163, 184, 0.25);
    background: rgba(15, 23, 42, 0.78);
    color: var(--text);
    font-size: 16px;
    outline: none;
    transition: border-color 0.15s, box-shadow 0.15s;
  }
  input.with-eye { padding-right: 48px; }
  input:focus { border-color: var(--accent); box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.22); }
  .eye-btn {
    position: absolute; right: 6px; top: 50%; transform: translateY(-50%);
    width: 36px; height: 36px; border: 0; background: transparent;
    color: var(--muted); border-radius: 8px; cursor: pointer;
    display: flex; align-items: center; justify-content: center; padding: 0;
  }
  .eye-btn:active { background: rgba(148, 163, 184, 0.15); }
  .checks { display: flex; flex-direction: column; gap: 10px; margin: 4px 0 20px; }
  .check { display: inline-flex; align-items: center; gap: 8px; font-size: 13.5px; color: #cbd5e1; cursor: pointer; user-select: none; }
  .check input { width: 17px; height: 17px; accent-color: var(--accent); margin: 0; }
  button[type="submit"] {
    width: 100%; height: 48px; border: 0; border-radius: 12px;
    background: linear-gradient(135deg, var(--accent), #4f46e5);
    color: #fff; font-size: 16px; font-weight: 600; cursor: pointer;
    box-shadow: 0 10px 24px rgba(59, 130, 246, 0.3);
    transition: transform 0.08s, opacity 0.15s;
  }
  button[type="submit"]:active { transform: scale(0.99); opacity: 0.92; }
  .foot { margin-top: 16px; text-align: center; font-size: 12px; color: var(--muted); }
</style>
</head>
<body>
  <main class="card">
    <div class="brand">
      <div class="logo">RC</div>
      <div>
        <h1>{{.Title}}</h1>
        <p class="sub">安全加密隧道 · 免无障碍远程控制</p>
      </div>
    </div>

    {{if .Error}}<div class="alert alert-err" id="errBox">{{.Error}}</div>{{else}}<div class="alert alert-err" id="errBox" style="display:none"></div>{{end}}
    {{if .Info}}<div class="alert alert-ok">{{.Info}}</div>{{end}}

    <form id="loginForm" name="login" method="POST" action="/_s8auth/login" autocomplete="on">
      <div class="field">
        <label class="lbl" for="username">账号</label>
        <div class="input-wrap">
          <input id="username" name="username" type="text" value="{{.Username}}"
                 placeholder="请输入账号" autocomplete="username"
                 enterkeyhint="next"
                 autocapitalize="none" autocorrect="off" spellcheck="false"
                 required>
        </div>
      </div>

      <div class="field">
        <label class="lbl" for="password">密码</label>
        <div class="input-wrap">
          <input id="password" name="password" type="password" class="with-eye"
                 placeholder="请输入密码" autocomplete="current-password"
                 enterkeyhint="done"
                 required>
          <button type="button" class="eye-btn" id="togglePwd" tabindex="-1" aria-label="显示或隐藏密码">
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z"></path>
              <circle cx="12" cy="12" r="3"></circle>
            </svg>
          </button>
        </div>
      </div>

      <div class="checks">
        <label class="check">
          <input type="checkbox" id="rememberSession" name="remember" value="1" checked>
          <span>记住登录状态（30 天免登录）</span>
        </label>
        <label class="check">
          <input type="checkbox" id="rememberCred" checked>
          <span>本机记住账号密码（下次自动回填）</span>
        </label>
      </div>

      <input type="hidden" id="nextUrl" name="next" value="{{.Next}}">
      <button type="submit" id="submitBtn">登 录</button>
    </form>

    <div class="foot">仅保存在当前设备浏览器本地，退出登录仍可自动回填</div>
  </main>
  <script>
    (function () {
      var STORE_KEY = 's8rc_saved_cred_v1';
      var form = document.getElementById('loginForm');
      var userEl = document.getElementById('username');
      var pwdEl = document.getElementById('password');
      var btnEye = document.getElementById('togglePwd');
      var rememberSession = document.getElementById('rememberSession');
      var rememberCred = document.getElementById('rememberCred');
      var nextEl = document.getElementById('nextUrl');
      var errBox = document.getElementById('errBox');
      var submitBtn = document.getElementById('submitBtn');

      function showErr(msg) {
        if (!errBox) return;
        errBox.textContent = msg;
        errBox.style.display = msg ? 'block' : 'none';
      }

      var filledLocal = false;
      try {
        var raw = localStorage.getItem(STORE_KEY);
        if (raw) {
          var parsed = JSON.parse(raw);
          if (parsed && parsed.u && parsed.p) {
            if (!userEl.value) userEl.value = parsed.u;
            if (!pwdEl.value) pwdEl.value = parsed.p;
            rememberCred.checked = true;
            filledLocal = true;
          }
        }
      } catch (_) {}

      if (!filledLocal && window.PasswordCredential && navigator.credentials && navigator.credentials.get) {
        navigator.credentials.get({ password: true, mediation: 'optional' }).then(function (cred) {
          if (cred && cred.type === 'password') {
            if (cred.id && !userEl.value) userEl.value = cred.id;
            if (cred.password && !pwdEl.value) pwdEl.value = cred.password;
          }
        }).catch(function () {});
      }

      rememberCred.addEventListener('change', function () {
        if (!rememberCred.checked) {
          try { localStorage.removeItem(STORE_KEY); } catch (_) {}
        }
      });

      if (btnEye && pwdEl) {
        btnEye.addEventListener('click', function () {
          var show = pwdEl.type === 'password';
          pwdEl.type = show ? 'text' : 'password';
          btnEye.style.color = show ? '#60a5fa' : '#94a3b8';
        });
      }

      if (form && userEl && pwdEl) {
        form.addEventListener('submit', function (e) {
          pwdEl.type = 'password';
          if (!window.fetch) return;
          e.preventDefault();
          showErr('');
          submitBtn.disabled = true;
          submitBtn.textContent = '登录中...';

          var body = new URLSearchParams();
          body.set('username', userEl.value.trim());
          body.set('password', pwdEl.value);
          if (rememberSession && rememberSession.checked) body.set('remember', '1');
          body.set('next', (nextEl && nextEl.value) || '/');

          fetch('/_s8auth/login', {
            method: 'POST',
            credentials: 'same-origin',
            headers: {
              'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8',
              'X-Login-Mode': 'ajax'
            },
            body: body.toString()
          }).then(function (res) {
            return res.json().then(function (data) { return { status: res.status, data: data }; });
          }).then(function (r) {
            if (!r.data || !r.data.ok) {
              showErr((r.data && r.data.error) || '登录失败，请重试');
              submitBtn.disabled = false;
              submitBtn.textContent = '登 录';
              return;
            }
            var u = userEl.value.trim();
            var p = pwdEl.value;
            try {
              if (rememberCred && rememberCred.checked) {
                localStorage.setItem(STORE_KEY, JSON.stringify({ u: u, p: p }));
              } else {
                localStorage.removeItem(STORE_KEY);
              }
            } catch (_) {}

            var go = function () { window.location.replace(r.data.next || '/'); };
            if (window.PasswordCredential && navigator.credentials && navigator.credentials.store) {
              try {
                var cred = new PasswordCredential({ id: u, password: p, name: u });
                Promise.race([
                  navigator.credentials.store(cred),
                  new Promise(function (resolve) { setTimeout(resolve, 600); })
                ]).then(go, go);
                return;
              } catch (_) {}
            }
            go();
          }).catch(function () {
            showErr('网络异常，请稍后重试');
            submitBtn.disabled = false;
            submitBtn.textContent = '登 录';
          });
        });
      }
    })();
  </script>
</body>
</html>
`))

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func loadConfig() config {
	user := strings.TrimSpace(os.Getenv("S8AUTH_USER"))
	pass := os.Getenv("S8AUTH_PASS")
	if user == "" || pass == "" {
		log.Fatal("S8AUTH_USER and S8AUTH_PASS must be set")
	}
	secretHex := strings.TrimSpace(os.Getenv("S8AUTH_SECRET"))
	var secret []byte
	if secretHex != "" {
		var err error
		secret, err = hex.DecodeString(secretHex)
		if err != nil || len(secret) < 16 {
			secret = []byte(secretHex)
		}
	} else {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			log.Fatal(err)
		}
	}
	secureCookie := !strings.EqualFold(os.Getenv("S8AUTH_SECURE_COOKIE"), "false")
	proxyIP := strings.TrimSpace(os.Getenv("S8AUTH_PROXY_IP"))
	if proxyIP == "" {
		// Backward-compatible alias
		proxyIP = strings.TrimSpace(os.Getenv("S8AUTH_NTT_IP"))
	}
	return config{
		listenAddr:   envOr("S8AUTH_LISTEN", "127.0.0.1:18082"),
		user:         user,
		pass:         pass,
		title:        envOr("S8AUTH_TITLE", "Android 远程控制"),
		frpPort:      envOr("S8AUTH_FRP_PORT", "7443"),
		adbSerial:    envOr("S8AUTH_ADB_SERIAL", "127.0.0.1:15555"),
		proxyIP:      proxyIP,
		proxyLabel:   envOr("S8AUTH_PROXY_LABEL", "代理"),
		secureCookie: secureCookie,
		secret:       secret,
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func renderLogin(w http.ResponseWriter, status int, data pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = loginTpl.Execute(w, data)
}

func main() {
	cfg := loadConfig()
	rl := newRateLimiter()
	mux := http.NewServeMux()

	mux.HandleFunc("/_s8auth/verify", func(w http.ResponseWriter, r *http.Request) {
		if cfg.verifyRequest(r) {
			w.Header().Set("X-Auth-User", cfg.user)
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	})

	mux.HandleFunc("/_s8auth/login", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			next := sanitizeNext(r.URL.Query().Get("next"))
			if cfg.verifyRequest(r) {
				http.Redirect(w, r, next, http.StatusSeeOther)
				return
			}
			info := ""
			if r.URL.Query().Get("logged_out") == "1" {
				info = "已安全退出登录"
			}
			renderLogin(w, http.StatusOK, pageData{
				Title: cfg.title,
				Next:  next,
				Info:  info,
			})
		case http.MethodPost:
			isAjax := r.Header.Get("X-Login-Mode") == "ajax"
			if err := r.ParseForm(); err != nil {
				if isAjax {
					writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式错误"})
				} else {
					renderLogin(w, http.StatusBadRequest, pageData{Title: cfg.title, Next: "/", Error: "请求格式错误"})
				}
				return
			}
			ip := clientIP(r)
			next := sanitizeNext(r.FormValue("next"))
			user := strings.TrimSpace(r.FormValue("username"))
			pass := r.FormValue("password")
			remember := r.FormValue("remember") == "1"

			if rl.isBlocked(ip) {
				log.Printf("[auth] blocked login ip=%s user=%q", ip, user)
				if isAjax {
					writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "尝试次数过多，请 5 分钟后再试"})
				} else {
					renderLogin(w, http.StatusTooManyRequests, pageData{
						Title:    cfg.title,
						Next:     next,
						Username: user,
						Error:    "尝试次数过多，请 5 分钟后再试",
					})
				}
				return
			}

			if !constEq(user, cfg.user) || !constEq(pass, cfg.pass) {
				rl.recordFail(ip)
				log.Printf("[auth] failed login ip=%s user=%q", ip, user)
				if isAjax {
					writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "账号或密码不正确，请重新输入"})
				} else {
					renderLogin(w, http.StatusUnauthorized, pageData{
						Title:    cfg.title,
						Next:     next,
						Username: user,
						Error:    "账号或密码不正确，请重新输入",
					})
				}
				return
			}

			rl.clear(ip)
			ttl := int64(sessionMaxAge)
			maxAge := 0
			if remember {
				ttl = int64(rememberMaxAge)
				maxAge = rememberMaxAge
			}
			tok := cfg.signToken(cfg.user, time.Now().Unix()+ttl)
			http.SetCookie(w, &http.Cookie{
				Name:     cookieName,
				Value:    tok,
				Path:     "/",
				MaxAge:   maxAge,
				HttpOnly: true,
				Secure:   cfg.secureCookie,
				SameSite: http.SameSiteLaxMode,
			})
			log.Printf("[auth] login ok ip=%s user=%s remember=%v", ip, cfg.user, remember)
			if isAjax {
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "next": next})
				return
			}
			http.Redirect(w, r, next, http.StatusSeeOther)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/_s8auth/logout", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.SetCookie(w, &http.Cookie{
			Name:     cookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			Secure:   cfg.secureCookie,
			SameSite: http.SameSiteLaxMode,
		})
		http.Redirect(w, r, "/_s8auth/login?logged_out=1", http.StatusSeeOther)
	})

	mux.HandleFunc("/_s8auth/mobile-helper.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, private")
		script := strings.ReplaceAll(mobileHelperJS, "__ADB_SERIAL__", cfg.adbSerial)
		_, _ = w.Write([]byte(script))
	})

	mux.HandleFunc("/_s8auth/tunnel-status", func(w http.ResponseWriter, r *http.Request) {
		if !cfg.verifyRequest(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		filter := fmt.Sprintf("( sport = :%s )", cfg.frpPort)
		outBytes, err := exec.Command("ss", "-Htn", "state", "established", filter).Output()
		out := strings.TrimSpace(string(outBytes))
		if err != nil || out == "" {
			writeJSON(w, http.StatusOK, map[string]any{"connected": false, "mode": "offline", "label": "离线"})
			return
		}
		if cfg.proxyIP != "" && strings.Contains(out, cfg.proxyIP) {
			writeJSON(w, http.StatusOK, map[string]any{"connected": true, "mode": "proxy", "label": cfg.proxyLabel})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"connected": true, "mode": "direct", "label": "直连"})
	})

	srv := &http.Server{
		Addr:              cfg.listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("[auth] s8-auth listening on %s (frpPort=%s)", cfg.listenAddr, cfg.frpPort)
	log.Fatal(srv.ListenAndServe())
}

const mobileHelperJS = `
(function () {
  if (window.__s8MobileHelperLoaded) return;
  window.__s8MobileHelperLoaded = true;

  var ADB_SERIAL = '__ADB_SERIAL__';

  var style = document.createElement('style');
  style.textContent = [
    '#s8-float-bar {',
    '  position: fixed;',
    '  right: 12px;',
    '  top: max(10px, env(safe-area-inset-top));',
    '  z-index: 2147483640;',
    '  display: inline-flex;',
    '  align-items: center;',
    '  gap: 6px;',
    '  padding: 5px 7px;',
    '  border-radius: 999px;',
    '  background: rgba(15, 23, 42, 0.8);',
    '  border: 1px solid rgba(148, 163, 184, 0.28);',
    '  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.38);',
    '  backdrop-filter: blur(10px);',
    '  -webkit-backdrop-filter: blur(10px);',
    '  touch-action: none;',
    '  user-select: none;',
    '  font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif;',
    '}',
    '#s8-float-bar.s8-idle { top: auto; bottom: calc(74px + env(safe-area-inset-bottom)); right: 12px; opacity: 0.9; }',
    '#s8-float-bar .s8-grip {',
    '  width: 14px; height: 26px;',
    '  display: inline-flex; align-items: center; justify-content: center;',
    '  color: rgba(148, 163, 184, 0.75); font-size: 12px; cursor: grab; letter-spacing: -1px;',
    '}',
    '#s8-float-bar button {',
    '  border: 0; border-radius: 999px; height: 28px; padding: 0 11px;',
    '  font-size: 12.5px; font-weight: 600; cursor: pointer;',
    '  display: inline-flex; align-items: center; gap: 4px;',
    '  white-space: nowrap; transition: opacity 0.15s, transform 0.08s;',
    '}',
    '#s8-float-bar button:active { transform: scale(0.96); opacity: 0.88; }',
    '#s8-btn-tools { background: rgba(59, 130, 246, 0.22); color: #93c5fd; }',
    '#s8-btn-full { background: rgba(37, 99, 235, 0.9); color: #fff; }',
    '#s8-btn-close { background: rgba(239, 68, 68, 0.88); color: #fff; }',
    '#s8-btn-logout { background: rgba(148, 163, 184, 0.22); color: #e2e8f0; }',
    '#s8-btn-logout.s8-confirm { background: rgba(239, 68, 68, 0.9); color: #fff; }',
    '#s8-route-badge {',
    '  display: inline-flex; align-items: center; gap: 5px;',
    '  height: 26px; padding: 0 9px; border-radius: 999px;',
    '  font-size: 12px; font-weight: 600; white-space: nowrap;',
    '  background: rgba(148, 163, 184, 0.18); color: #cbd5e1;',
    '}',
    '#s8-route-badge .s8-dot { width: 7px; height: 7px; border-radius: 50%; background: #94a3b8; }',
    '#s8-route-badge.s8-proxy { background: rgba(16, 185, 129, 0.2); color: #6ee7b7; }',
    '#s8-route-badge.s8-proxy .s8-dot { background: #34d399; }',
    '#s8-route-badge.s8-direct { background: rgba(56, 189, 248, 0.2); color: #7dd3fc; }',
    '#s8-route-badge.s8-direct .s8-dot { background: #38bdf8; }',
    '#s8-route-badge.s8-offline { background: rgba(239, 68, 68, 0.22); color: #fca5a5; }',
    '#s8-route-badge.s8-offline .s8-dot { background: #f87171; }',
    'canvas { -webkit-touch-callout: none !important; -webkit-user-select: none !important; user-select: none !important; touch-action: none !important; }'
  ].join('\n');
  document.head.appendChild(style);

  document.addEventListener('contextmenu', function (e) {
    if (e.target && (e.target.tagName === 'CANVAS' || (e.target.closest && e.target.closest('#s8-float-bar')))) {
      e.preventDefault();
    }
  }, { passive: false });

  var bar = document.createElement('div');
  bar.id = 's8-float-bar';
  bar.className = 's8-idle';
  bar.innerHTML =
    '<span class="s8-grip" title="按住拖动">⋮⋮</span>' +
    '<span id="s8-route-badge" title="当前隧道线路"><span class="s8-dot"></span><span id="s8-route-txt">检测中</span></span>' +
    '<button id="s8-btn-tools" type="button" style="display:none">工具栏</button>' +
    '<button id="s8-btn-close" type="button" style="display:none">✕ 断开</button>' +
    '<button id="s8-btn-full" type="button">全屏控屏</button>' +
    '<button id="s8-btn-logout" type="button">退出登录</button>';
  document.body.appendChild(bar);

  var routeBadge = document.getElementById('s8-route-badge');
  var routeTxt = document.getElementById('s8-route-txt');
  var btnTools = document.getElementById('s8-btn-tools');
  var btnClose = document.getElementById('s8-btn-close');
  var btnFull = document.getElementById('s8-btn-full');
  var btnLogout = document.getElementById('s8-btn-logout');

  function findPlayerCanvas() {
    var canvases = document.querySelectorAll('canvas');
    for (var i = 0; i < canvases.length; i++) {
      var r = canvases[i].getBoundingClientRect();
      if (r.width >= 120 && r.height >= 160) return canvases[i];
    }
    return null;
  }

  function hasActivePlayer() {
    if (findPlayerCanvas()) return true;
    if (document.querySelector('[data-player-toolbar]')) return true;
    if (document.querySelector('button[aria-label="关闭小窗"]')) return true;
    if (document.querySelector('button[aria-label="展开工具条"]')) return true;
    if (window.location.pathname.indexOf('/player') === 0) return true;
    return false;
  }

  function revealNativeToolbar(onReady) {
    var existing = document.querySelector('[data-player-toolbar]');
    if (existing) {
      try { existing.dispatchEvent(new MouseEvent('mouseenter', { bubbles: false })); } catch (_) {}
      if (onReady) onReady(existing);
      return;
    }
    var canvas = findPlayerCanvas();
    var node = canvas || document.body;
    for (var depth = 0; node && depth < 8; depth++) {
      var rect = node.getBoundingClientRect ? node.getBoundingClientRect() : null;
      if (rect && rect.height >= 180) {
        try {
          node.dispatchEvent(new PointerEvent('pointermove', {
            bubbles: true,
            clientX: rect.left + rect.width / 2,
            clientY: rect.top + 8,
            pointerType: 'mouse'
          }));
        } catch (_) {}
      }
      node = node.parentElement;
    }
    setTimeout(function () {
      var handle = document.querySelector('button[aria-label="展开工具条"]');
      if (handle) handle.click();
      setTimeout(function () {
        var tb = document.querySelector('[data-player-toolbar]');
        if (tb) {
          try { tb.dispatchEvent(new MouseEvent('mouseenter', { bubbles: false })); } catch (_) {}
        }
        if (onReady) onReady(tb);
      }, 60);
    }, 60);
  }

  btnTools.addEventListener('click', function (e) {
    e.stopPropagation();
    revealNativeToolbar(function (tb) {
      if (tb) {
        try { tb.dispatchEvent(new MouseEvent('mouseenter', { bubbles: false })); } catch (_) {}
      }
    });
  });

  btnClose.addEventListener('click', function (e) {
    e.stopPropagation();
    var closeBtn = document.querySelector('button[aria-label="关闭小窗"]');
    if (closeBtn) { closeBtn.click(); return; }
    revealNativeToolbar(function () {
      var cb = document.querySelector('button[aria-label="关闭小窗"]');
      if (cb) { cb.click(); return; }
      if (window.location.pathname !== '/') {
        window.location.href = '/';
      } else {
        window.location.reload();
      }
    });
  });

  btnFull.addEventListener('click', function (e) {
    e.stopPropagation();
    window.location.assign('/player?serial=' + encodeURIComponent(ADB_SERIAL));
  });

  var logoutArmed = false;
  var logoutTimer = null;
  btnLogout.addEventListener('click', function (e) {
    e.stopPropagation();
    if (!logoutArmed) {
      logoutArmed = true;
      btnLogout.textContent = '确认退出?';
      btnLogout.className = 's8-confirm';
      clearTimeout(logoutTimer);
      logoutTimer = setTimeout(function () {
        logoutArmed = false;
        btnLogout.textContent = '退出登录';
        btnLogout.className = '';
      }, 3000);
      return;
    }
    clearTimeout(logoutTimer);
    window.location.assign('/_s8auth/logout');
  });

  var dragState = null;
  var customPos = false;
  bar.addEventListener('pointerdown', function (e) {
    if (e.target && e.target.tagName === 'BUTTON') return;
    var r = bar.getBoundingClientRect();
    dragState = { dx: e.clientX - r.left, dy: e.clientY - r.top };
    try { bar.setPointerCapture(e.pointerId); } catch (_) {}
  });
  bar.addEventListener('pointermove', function (e) {
    if (!dragState) return;
    customPos = true;
    var maxX = Math.max(4, window.innerWidth - bar.offsetWidth - 4);
    var maxY = Math.max(4, window.innerHeight - bar.offsetHeight - 4);
    var x = Math.min(Math.max(4, e.clientX - dragState.dx), maxX);
    var y = Math.min(Math.max(4, e.clientY - dragState.dy), maxY);
    bar.style.left = x + 'px';
    bar.style.top = y + 'px';
    bar.style.right = 'auto';
    bar.style.bottom = 'auto';
  });
  bar.addEventListener('pointerup', function () { dragState = null; });
  bar.addEventListener('pointercancel', function () { dragState = null; });

  var lastActive = null;
  function syncState() {
    var active = hasActivePlayer();
    if (active === lastActive) return;
    lastActive = active;
    btnTools.style.display = active ? 'inline-flex' : 'none';
    btnClose.style.display = active ? 'inline-flex' : 'none';
    btnFull.style.display = active ? 'none' : 'inline-flex';
    btnLogout.style.display = active ? 'none' : 'inline-flex';
    if (!customPos) {
      bar.className = active ? '' : 's8-idle';
    }
  }

  function pollRoute() {
    if (document.hidden) return;
    fetch('/_s8auth/tunnel-status', { credentials: 'same-origin', cache: 'no-store' })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (d) {
        if (!d || !routeBadge || !routeTxt) return;
        routeTxt.textContent = d.label || '未知';
        routeBadge.className = d.mode === 'proxy' ? 's8-proxy' : (d.mode === 'direct' ? 's8-direct' : 's8-offline');
      })
      .catch(function () {});
  }

  syncState();
  pollRoute();
  setInterval(syncState, 600);
  setInterval(pollRoute, 10000);
  document.addEventListener('visibilitychange', function () {
    if (!document.hidden) pollRoute();
  });
})();
`
