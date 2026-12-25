package main

import (
	"bufio"
	"fmt"
	"os"
	osuser "os/user"
	"strings"

	"github.com/ProjAnvil/coffer/internal/core"
	"github.com/ProjAnvil/coffer/internal/tui"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func initCmd() *cobra.Command {
	var repo, branch, userArg string
	var personal bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "create Coffer keypair and local config",
		RunE: func(c *cobra.Command, _ []string) error {
			if repo == "" {
				repo = os.Getenv("COFFER_REPO")
			}
			if repo == "" {
				var err error
				repo, err = readLine("vault repo (owner/repo)")
				if err != nil {
					return fmt.Errorf("vault repo is required: %w", err)
				}
			}
			if err := core.ValidateRepo(repo); err != nil {
				return err
			}
			user := strings.TrimSpace(userArg)
			if user == "" {
				user = strings.TrimSpace(os.Getenv("COFFER_USER"))
			}
			if personal && user == "" {
				if u, err := osuser.Current(); err == nil {
					user = u.Username
				}
			}
			if user != "" {
				var err error
				user, err = core.NormalizeUser(user)
				if err != nil {
					return fmt.Errorf("invalid --user: %w", err)
				}
			}
			if personal {
				branch = "users/" + user
			}
			if err := core.ValidateBranch(branch); err != nil {
				return err
			}

			exists, err := core.IdentityExists()
			if err != nil {
				return err
			}
			recipient, err := core.Init(repo, branch, user)
			if err != nil {
				return err
			}
			if exists && c.Flags().Changed("branch") && !personal {
				if err := core.SaveConfig(core.Config{Repo: repo, Branch: branch, User: user}); err != nil {
					return err
				}
			}
			if personal {
				cfg, err := core.LoadConfig()
				if err != nil {
					return err
				}
				if err := core.EnsureUserBranch(core.NewClient(cfg), branch); err != nil {
					return fmt.Errorf("create personal branch %q: %w", branch, err)
				}
				fmt.Printf("personal branch: %s\n", branch)
				fmt.Printf("add to coffer.yaml: branch: %s\n", branch)
			}
			if recipient == "" {
				if personal || c.Flags().Changed("branch") || user != "" {
					fmt.Println("identity already exists; local config updated")
				} else {
					fmt.Println("identity already exists; nothing to do")
				}
				return nil
			}
			fmt.Printf("recipient: %s...\n", recipient[:16])
			return nil
		},
	}
	cmd.Flags().StringVar(&repo, "repo", "", "vault repo as owner/repo")
	cmd.Flags().StringVar(&branch, "branch", core.DefaultBranch, "vault branch")
	cmd.Flags().StringVar(&userArg, "user", "", "Coffer user name for @USER expressions and personal branch")
	cmd.Flags().BoolVar(&personal, "personal-branch", false, "use a dedicated users/<user> branch")
	return cmd
}

func addCmd() *cobra.Command {
	var templateID, fieldsSpec string
	cmd := &cobra.Command{
		Use:   "add",
		Short: "fill a profile, encrypt, upload",
		RunE: func(_ *cobra.Command, _ []string) error {
			if useTUI() {
				return tui.Run("add")
			}
			return runAdd(templateID, fieldsSpec)
		},
	}
	cmd.Flags().StringVar(&templateID, "template", "llm", "template id")
	cmd.Flags().StringVar(&fieldsSpec, "fields", "", "comma-separated field ids overriding the template (free-form fields; prompts read one value per line)")
	return cmd
}

func setCmd() *cobra.Command {
	var profile, field string
	cmd := &cobra.Command{
		Use:   "set",
		Short: "rotate one field value",
		RunE: func(_ *cobra.Command, _ []string) error {
			if useTUI() {
				return tui.Run("set")
			}
			return runSet(profile, field)
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "", "profile name")
	cmd.Flags().StringVar(&field, "field", "", "field name")
	return cmd
}

// templateFromMeta resolves the template for an existing profile: a known
// builtin id, or the meta's own field snapshot (custom --fields profiles).
func templateFromMeta(m *core.Meta) (core.Template, error) {
	if tpl, err := core.GetTemplate(m.Template.ID); err == nil {
		return tpl, nil
	}
	if len(m.Template.Fields) == 0 {
		return core.Template{}, fmt.Errorf("meta carries no field list")
	}
	tpl := core.Template{ID: m.Template.ID, Version: m.Template.Version}
	for _, name := range m.Template.Fields {
		tpl.Fields = append(tpl.Fields, core.Field{ID: name, Prompt: name, Type: "string"})
	}
	return tpl, nil
}

func runAdd(templateID, fieldsSpec string) error {
	tpl, err := core.GetTemplate(templateID)
	if err != nil {
		return err
	}
	if fieldsSpec != "" {
		// Free-form fields override the built-in template. The field list
		// is snapshotted into the profile's .meta, so readers stay
		// commit-pinned to exactly these fields.
		tpl = core.Template{ID: "custom", Version: 1}
		for _, name := range strings.Split(fieldsSpec, ",") {
			name = strings.TrimSpace(name)
			if name == "" {
				return fmt.Errorf("empty field name in --fields")
			}
			tpl.Fields = append(tpl.Fields, core.Field{ID: name, Prompt: name, Type: "string"})
		}
	}
	profile, err := readLine("profile")
	if err != nil {
		return err
	}
	if err := core.ValidateProfile(profile); err != nil {
		return err
	}
	cfg, err := core.LoadConfig()
	if err != nil {
		return err
	}
	// Check existence before collecting the remaining fields.
	client := core.NewClient(cfg)
	if _, err := client.Get(core.MetaPath(profile), cfg.Branch); err == nil {
		return fmt.Errorf("profile %q already exists", profile)
	} else if err != core.ErrNotFound {
		return err
	}

	values := make(map[string][]byte, len(tpl.Fields))
	for _, f := range tpl.Fields {
		var v []byte
		if f.Type == "secret" {
			v, err = readSecret(f.Prompt)
		} else {
			var s string
			s, err = readLine(f.Prompt)
			v = []byte(s)
		}
		if err != nil {
			return err
		}
		values[f.ID] = v
	}
	return core.Add(client, tpl, profile, values)
}

func runSet(profile, field string) error {
	if profile == "" {
		s, err := readLine("profile")
		if err != nil {
			return err
		}
		profile = s
	}
	if field == "" {
		s, err := readLine("field")
		if err != nil {
			return err
		}
		field = s
	}
	cfg, err := core.LoadConfig()
	if err != nil {
		return err
	}
	client := core.NewClient(cfg)
	metaFile, err := client.Get(core.MetaPath(profile), cfg.Branch)
	if err != nil {
		return fmt.Errorf("meta for %q: %w", profile, err)
	}
	metaBytes, err := metaFile.Bytes()
	if err != nil {
		return err
	}
	meta, err := core.ParseMeta(metaBytes, profile)
	if err != nil {
		return err
	}
	tpl, err := templateFromMeta(meta)
	if err != nil {
		return err
	}
	f, err := tpl.Field(field)
	if err != nil {
		return err
	}
	var value []byte
	if f.Type == "secret" {
		value, err = readSecret(f.Prompt)
	} else {
		var s string
		s, err = readLine(f.Prompt)
		value = []byte(s)
	}
	if err != nil {
		return err
	}
	return core.Set(client, tpl, profile, field, value)
}

func verifyCmd() *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "fetch and decrypt a profile in memory; print field names and versions only",
		RunE: func(_ *cobra.Command, _ []string) error {
			p, err := core.ReadProjectConfig(configPath)
			if err != nil {
				return err
			}
			cfg, err := core.LoadConfig()
			if err != nil {
				return err
			}
			ids, err := core.LoadIdentities()
			if err != nil {
				return err
			}
			res, err := core.Load(core.NewGitHubFetcher(cfg, p.Ref()), ids, p, nil)
			if err != nil {
				return err
			}
			summary, err := res.FieldSummary()
			if err != nil {
				return err
			}
			fmt.Println(string(summary))
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "coffer.yaml", "project config path")
	return cmd
}

// lineReader is shared across prompts. A new bufio.Reader per call would
// read ahead and drop the remaining lines from the same stdin stream.
var lineReader = bufio.NewReader(os.Stdin)

func readLine(prompt string) (string, error) {
	fmt.Printf("%s: ", prompt)
	s, err := lineReader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimRight(s, "\r\n"), nil
}

func readSecret(prompt string) ([]byte, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		fmt.Printf("%s: ", prompt)
		b, err := term.ReadPassword(fd)
		fmt.Println()
		return b, err
	}
	if v := os.Getenv("COFFER_API_KEY"); v != "" {
		return []byte(v), nil
	}
	return nil, fmt.Errorf("no tty and COFFER_API_KEY unset")
}
