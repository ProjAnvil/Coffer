package coffer

import (
	"bufio"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// envExpr matches one ${coffer:<key>} expression anywhere in a value. The
// key is either "<field>" (the pinned profile's field) or
// "<profile>.<field>" (explicit cross-profile). A flat @USER token is
// expanded before lookup. Non-coffer ${...} forms pass through untouched.
var envExpr = regexp.MustCompile(`\$\{coffer:([A-Za-z0-9_@.-]+)}`)

var (
	varExpr     = regexp.MustCompile(`@([A-Za-z][A-Za-z0-9_]*)`)
	keyRe       = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	profileRe   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	fieldRe     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
	userCleanRe = regexp.MustCompile(`[^a-z0-9]+`)
)

// resolveUser returns the normalized Coffer user name from COFFER_USER,
// ~/.config/coffer/config.yaml (user), or the OS user name.
func resolveUser() (string, error) {
	raw := strings.TrimSpace(os.Getenv("COFFER_USER"))
	if raw == "" {
		if home, err := os.UserHomeDir(); err == nil {
			if b, err := os.ReadFile(filepath.Join(home, ".config", "coffer", "config.yaml")); err == nil {
				var c struct {
					User string `yaml:"user"`
				}
				if yaml.Unmarshal(b, &c) == nil {
					raw = c.User
				}
			}
		}
	}
	if raw == "" {
		if u, err := user.Current(); err == nil {
			raw = u.Username
		}
	}
	for _, r := range raw {
		if r > 0x7f {
			return "", fmt.Errorf("coffer: cannot resolve user %q: non-ASCII", raw)
		}
	}
	u := strings.Trim(userCleanRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(raw)), "-"), "-")
	if !profileRe.MatchString(u) {
		return "", fmt.Errorf("coffer: cannot resolve user %q: set COFFER_USER", raw)
	}
	return u, nil
}

func expandKeyVars(key string) (string, error) {
	var user string
	var varErr error
	out := varExpr.ReplaceAllStringFunc(key, func(m string) string {
		if m[1:] != "USER" {
			varErr = fmt.Errorf("coffer: unknown variable %q", m)
			return m
		}
		if user == "" {
			var err error
			user, err = resolveUser()
			if err != nil {
				varErr = err
				return m
			}
		}
		return user
	})
	if varErr != nil {
		return "", varErr
	}
	if !keyRe.MatchString(out) {
		return "", fmt.Errorf("coffer: invalid key %q", key)
	}
	return out, nil
}

// EnvExpander resolves ${coffer:<key>} expressions against the vault. The
// zero value is not usable: build one with NewEnvExpander. Profiles load
// once and are cached; plaintext stays in memory.
type EnvExpander struct {
	opts Options
	dir  string // directory of the coffer.yaml / env file, for ConfigPath

	pinnedCache *projectConfig
	loaded      map[string]*Result // profile -> decrypted fields
}

// NewEnvExpander builds an expander over a project directory (the place
// coffer.yaml lives). The options may carry Token/Identity/APIBase; the
// profile/repo/commit come from the pinned coffer.yaml.
func NewEnvExpander(dir string, opts Options) *EnvExpander {
	opts.ConfigPath = filepath.Join(dir, "coffer.yaml")
	return &EnvExpander{opts: opts, dir: dir, loaded: map[string]*Result{}}
}

// Expand replaces every ${coffer:<key>} in s with its decrypted value.
// Missing fields and unreachable profiles are errors - a template that
// silently half-expands is worse than a loud failure.
func (e *EnvExpander) Expand(s string) (string, error) {
	var loadErr error
	out := envExpr.ReplaceAllStringFunc(s, func(m string) string {
		if loadErr != nil {
			return m
		}
		key := envExpr.FindStringSubmatch(m)[1]
		v, err := e.lookup(key)
		if err != nil {
			loadErr = err
			return m
		}
		return v
	})
	if loadErr != nil {
		return "", loadErr
	}
	return out, nil
}

// lookup resolves one key: "<field>" against the pinned profile, or
// "<profile>.<field>" against the same pinned repo+commit (a commit is a
// whole-vault snapshot, so cross-profile reads at the same pin are exact).
// Neither profile nor field names may contain dots, so the first dot is
// always the split.
func (e *EnvExpander) lookup(key string) (string, error) {
	key, err := expandKeyVars(key)
	if err != nil {
		return "", err
	}
	profile, field := "", key
	if i := strings.Index(key, "."); i > 0 && i < len(key)-1 {
		profile, field = key[:i], key[i+1:]
	}
	if profile == "" {
		p, err := e.pinned()
		if err != nil {
			return "", err
		}
		profile = p.Profile
	}
	if !profileRe.MatchString(profile) || !fieldRe.MatchString(field) {
		return "", fmt.Errorf("coffer: invalid key %q", key)
	}
	res, ok := e.loaded[profile]
	if !ok {
		opts := e.opts
		p, _ := e.pinned()
		if p != nil && profile == p.Profile {
			// The pinned profile rides the config file (repo+commit+name).
			opts.Profile = ""
		} else {
			// Cross-profile: resolveConfig ignores opts.Profile whenever
			// ConfigPath is set, so spell the triple out explicitly:
			// same repo and commit as the pin, different profile.
			p, err := e.pinned()
			if err != nil {
				return "", err
			}
			opts.Profile, opts.Repo, opts.Commit, opts.Branch = profile, p.Repo, p.Commit, p.Branch
			opts.ConfigPath = ""
		}
		var err error
		res, err = Load(opts)
		if err != nil {
			return "", fmt.Errorf("coffer: load %q for ${coffer:%s}: %w", profile, key, err)
		}
		e.loaded[profile] = res
	}
	v, ok := res.Get(field)
	if !ok {
		return "", fmt.Errorf("coffer: profile %q has no field %q", profile, field)
	}
	return v, nil
}

// pinned reads the coffer.yaml the expander was built with. The result is
// memoized: e.pinnedProfile caches the name for the fast path.
func (e *EnvExpander) pinned() (*projectConfig, error) {
	if e.pinnedCache != nil {
		return e.pinnedCache, nil
	}
	p, err := resolveConfig(e.opts)
	if err != nil {
		return nil, err
	}
	e.pinnedCache = p
	return p, nil
}

// ResolveEnvFile reads a .env-format file and returns its full key-to-value
// map with every ${coffer:<key>} expression expanded. Comments and blank
// lines are skipped; plain values pass through verbatim; a value may mix
// expressions with literal text.
func (e *EnvExpander) ResolveEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("coffer: open %s: %w", path, err)
	}
	defer f.Close()

	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		expanded, err := e.Expand(strings.TrimSpace(v))
		if err != nil {
			return nil, fmt.Errorf("coffer: %s: %w", k, err)
		}
		out[k] = expanded
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("coffer: scan %s: %w", path, err)
	}
	return out, nil
}
