package browser

import (
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	_ "modernc.org/sqlite"
)

// braveCookieFile is the cookie database Brave wrote last, across its ordinary, Snap and Flatpak installs, or "".
func braveCookieFile() (newest string) {
	home, _ := os.UserHomeDir()
	var latest time.Time
	for _, root := range []string{".config", "snap/brave/current/.config", ".var/app/com.brave.Browser/config"} {
		for _, inside := range []string{"*/Cookies", "*/Network/Cookies"} {
			found, _ := filepath.Glob(filepath.Join(home, root, "BraveSoftware/Brave-Browser", inside))
			for _, path := range found {
				if info, err := os.Stat(path); err == nil && info.ModTime().After(latest) {
					newest, latest = path, info.ModTime()
				}
			}
		}
	}
	return newest
}

// HasBrave reports whether there is a Brave profile to take a login from.
func HasBrave() bool { return braveCookieFile() != "" }

// keyringPassword asks the desktop keyring for the password Brave encrypts v11 cookies with.
func keyringPassword(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	bus, err := dbus.SessionBus()
	if err != nil {
		return "", err
	}
	const name = "org.freedesktop.secrets"
	service := bus.Object(name, "/org/freedesktop/secrets")
	var unused dbus.Variant
	var session dbus.ObjectPath
	if err := service.CallWithContext(ctx, "org.freedesktop.Secret.Service.OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&unused, &session); err != nil {
		return "", err
	}
	var open, locked []dbus.ObjectPath
	if err := service.CallWithContext(ctx, "org.freedesktop.Secret.Service.SearchItems", 0, map[string]string{"application": "brave"}).Store(&open, &locked); err != nil {
		return "", err
	}
	if len(open) == 0 {
		return "", errors.New("Brave's key is not readable in the keyring; the owner may need to unlock it")
	}
	var secret struct {
		Session       dbus.ObjectPath
		Params, Value []byte
		Type          string
	}
	err = bus.Object(name, open[0]).CallWithContext(ctx, "org.freedesktop.Secret.Item.GetSecret", 0, session).Store(&secret)
	return string(secret.Value), err
}

// cookieKey derives Chromium's Linux cookie key from a password.
func cookieKey(password string) []byte {
	key, _ := pbkdf2.Key(sha1.New, password, []byte("saltysalt"), 1, 16)
	return key
}

// decrypt opens one v10 or v11 value. Input: the stored bytes, the key for their version, and whether the plaintext starts with the SHA-256 of the cookie's domain.
func decrypt(data, key []byte, host string, hashed bool) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil || len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return "", errors.New("Brave's cookie is in a form June cannot read")
	}
	plain := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, []byte(strings.Repeat(" ", aes.BlockSize))).CryptBlocks(plain, data)
	end := len(plain) - int(plain[len(plain)-1])
	if end < 0 || end < len(plain)-aes.BlockSize {
		return "", errors.New("Brave's cookie did not open with the key in the keyring")
	}
	plain = plain[:end]
	if hashed {
		sum := sha256.Sum256([]byte(host))
		if !slices.Equal(plain[:min(len(sum), len(plain))], sum[:]) {
			return "", errors.New("Brave's cookie did not open with the key in the keyring")
		}
		plain = plain[len(sum):]
	}
	return string(plain), nil
}

// braveCookies reads one site's cookies from Brave, decrypted, in the shape Storage.setCookies takes. Partitioned cookies are left behind.
func braveCookies(ctx context.Context, site string) ([]map[string]any, error) {
	// immutable reads the file without the lock a running Brave holds on it, and writes nothing.
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: braveCookieFile(), RawQuery: "mode=ro&immutable=1"}).String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var version string
	if err := db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='version'`).Scan(&version); err != nil {
		return nil, err
	}
	schema, _ := strconv.Atoi(version)
	rows, err := db.QueryContext(ctx, `SELECT host_key, name, value, encrypted_value, path, expires_utc, is_secure, is_httponly, samesite FROM cookies WHERE top_frame_site_key='' AND (host_key=?1 OR substr(host_key, -length(?1)-1)='.'||?1)`, site)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := map[string][]byte{"v10": cookieKey("peanuts")}
	var cookies []map[string]any
	// unread is why the last cookie that had to be skipped could not be read.
	var unread error
	asked := false
	for rows.Next() {
		var host, name, value, path string
		var sealed []byte
		var expires int64
		var secure, httpOnly bool
		var sameSite int
		if err := rows.Scan(&host, &name, &value, &sealed, &path, &expires, &secure, &httpOnly, &sameSite); err != nil {
			return nil, err
		}
		if len(sealed) > 3 {
			version := string(sealed[:3])
			if version == "v11" && !asked {
				asked = true
				if password, err := keyringPassword(ctx); err != nil {
					unread = err
				} else {
					keys[version] = cookieKey(password)
				}
			}
			if keys[version] == nil {
				unread = cmp.Or(unread, errors.New("Brave protects this cookie in a way June cannot read"))
				continue
			}
			if value, err = decrypt(sealed[3:], keys[version], host, schema >= 24); err != nil {
				unread = err
				continue
			}
		}
		c := map[string]any{"name": name, "value": value, "path": path, "secure": secure, "httpOnly": httpOnly}
		// A domain without a leading dot belongs to that host alone, which an address says and a domain does not.
		if strings.HasPrefix(host, ".") {
			c["domain"] = host
		} else if secure {
			c["url"] = "https://" + host + "/"
		} else {
			c["url"] = "http://" + host + "/"
		}
		if sameSite >= 0 && sameSite <= 2 {
			c["sameSite"] = []string{"None", "Lax", "Strict"}[sameSite]
		}
		// Brave counts microseconds from 1601, and 0 marks a cookie that ends with the browser.
		if expires > 0 {
			c["expires"] = float64(expires)/1e6 - 11644473600
		}
		cookies = append(cookies, c)
	}
	if len(cookies) == 0 && unread != nil {
		return nil, unread
	}
	return cookies, rows.Err()
}
