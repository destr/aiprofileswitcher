package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"aiprofileswitcher/internal/claude"
	"aiprofileswitcher/internal/config"
	"aiprofileswitcher/internal/profile"
	"aiprofileswitcher/internal/provider"
	"aiprofileswitcher/internal/secret"
	"aiprofileswitcher/internal/service"
	"aiprofileswitcher/internal/tui"
)

var (
	version          = "dev"
	settingsOverride string
)

func Execute() error {
	root := &cobra.Command{
		Use:   "aps",
		Short: "Switch Claude Code model profiles",
		Long: "aps manages portable Claude Code model profiles and applies them to settings.json.\n" +
			"Run without arguments to open the TUI.",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			settingsOverride, _ = cmd.Flags().GetString("settings")
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			return tui.Run(svc)
		},
	}
	root.PersistentFlags().String("settings", "", "use this settings.json instead of the configured path")

	root.AddCommand(
		listCmd(),
		showCmd(),
		applyCmd(),
		currentCmd(),
		modelsCmd(),
		tokenCmd(),
		providersCmd(),
		configCmd(),
		importCmd(),
		doctorCmd(),
		undoCmd(),
		versionCmd(),
	)
	return root.Execute()
}

func newService() (*service.Service, error) {
	cfg, err := config.LoadOrCreate()
	if err != nil {
		return nil, err
	}
	if settingsOverride != "" {
		cfg.SettingsPath = config.Resolve(settingsOverride)
	}
	return service.New(cfg)
}

func listCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List profiles",
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			profiles, warnings, err := svc.ListProfiles()
			if err != nil {
				return err
			}
			for _, warning := range warnings {
				fmt.Fprintln(os.Stderr, "warning:", warning)
			}
			if len(profiles) == 0 {
				fmt.Printf("No profiles in %s\n", svc.Cfg.ProfilesDir)
				return nil
			}
			active, _ := svc.ActiveProfile(profiles)
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tPROVIDER\tACTIVE\tDIRECTORY")
			for _, p := range profiles {
				mark := ""
				if active != nil && active.Name == p.Name {
					mark = "yes"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", p.Name, p.Provider, mark, svc.Profiles.PathFor(p.Name))
			}
			return w.Flush()
		},
	}
}

func showCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <profile>",
		Short: "Show a profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			p, err := svc.FindProfile(args[0])
			if err != nil {
				return err
			}
			fmt.Printf("%s (%s · %s)\n", p.Name, p.Provider, svc.ProviderLabel(p.Provider))
			if base := p.BaseURL; base != "" {
				fmt.Printf("Base URL: %s\n", base)
			} else {
				fmt.Printf("Base URL: %s (provider default)\n", svc.ProviderBaseURL(p.Provider))
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			for _, key := range profile.EnvKeys {
				fmt.Fprintf(w, "  %s\t%s\n", key, p.Models[key])
			}
			return w.Flush()
		},
	}
}

func applyCmd() *cobra.Command {
	var dryRun, yes bool
	cmd := &cobra.Command{
		Use:   "apply <profile>",
		Short: "Apply a profile to settings.json",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			p, err := svc.FindProfile(args[0])
			if err != nil {
				return err
			}
			if err := p.Validate(); err != nil {
				return err
			}
			diff, err := svc.DiffProfile(p)
			if err != nil {
				return err
			}
			printDiff(diff)

			if dryRun {
				return nil
			}
			if len(diff) == 0 {
				fmt.Println("Settings already match this profile.")
				return nil
			}
			if !yes {
				if !term.IsTerminal(int(os.Stdin.Fd())) {
					return fmt.Errorf("refusing to apply without --yes in non-interactive mode")
				}
				if !confirm("Apply these changes?") {
					fmt.Println("Cancelled.")
					return nil
				}
			}
			res, err := svc.ApplyProfile(p)
			if err != nil {
				return err
			}
			fmt.Printf("Applied %q. Backup: %s\n", p.Name, res.Backup)
			fmt.Println("Restart Claude Code (or start a new session) to pick up the models.")
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show changes without writing")
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	return cmd
}

// matchSummary returns all exact profile names and the closest partial match.
func matchSummary(matches []service.ProfileMatch) ([]string, *service.ProfileMatch) {
	var exact []string
	var closest *service.ProfileMatch
	for i := range matches {
		m := &matches[i]
		if m.Exact {
			exact = append(exact, m.Profile.Name)
			continue
		}
		if closest == nil || m.Matched > closest.Matched {
			closest = m
		}
	}
	return exact, closest
}

func currentCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "current",
		Short: "Show the current model values",
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			current, err := svc.Current()
			if err != nil {
				return err
			}
			profiles, _, err := svc.ListProfiles()
			if err != nil {
				return err
			}
			matches, err := svc.MatchProfiles(profiles)
			if err != nil {
				return err
			}
			exact, closest := matchSummary(matches)
			switch {
			case len(exact) > 0:
				fmt.Printf("Profile: %s\n\n", strings.Join(exact, ", "))
			case closest != nil && closest.Matched > 0:
				fmt.Printf("Profile: no exact match; closest is %s (%d/%d)\n\n", closest.Profile.Name, closest.Matched, closest.Total)
			default:
				fmt.Println("Profile: not determined")
				fmt.Println()
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			for _, key := range profile.EnvKeys {
				fmt.Fprintf(w, "%s\t%s\n", key, current[key])
			}
			fmt.Fprintf(w, "%s\t%s\n", profile.BaseURLKey, current[profile.BaseURLKey])
			return w.Flush()
		},
	}
}

func modelsCmd() *cobra.Command {
	var refresh, all, asJSON bool
	var providerID string
	cmd := &cobra.Command{
		Use:   "models",
		Short: "List models from the provider",
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			if providerID == "" {
				providerID = svc.ProviderID
			}
			if _, ok := svc.Cfg.Provider(providerID); !ok {
				return fmt.Errorf("provider %q is not configured", providerID)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			models, fromCache, err := svc.ModelsFor(ctx, providerID, refresh)
			if err != nil {
				return err
			}
			if !all {
				models = provider.ChatModels(models, true)
			}
			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(models)
			}
			if fromCache {
				fmt.Println("(from cache)")
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tID\tCONTEXT\tTOOLS\tFREE")
			for _, m := range models {
				fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n",
					m.DisplayName(), m.ID, m.Context, yesNo(m.Tools), yesNo(m.Free))
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "ignore the cache and fetch now")
	cmd.Flags().BoolVar(&all, "all", false, "show all model types")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	cmd.Flags().StringVar(&providerID, "provider", "", "provider id (default: configured provider)")
	return cmd
}

func tokenCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Manage the provider API token",
	}
	var providerID string
	cmd.PersistentFlags().StringVar(&providerID, "provider", "", "provider id (default: configured provider)")
	providerOrDefault := func(svc *service.Service) (string, error) {
		if providerID == "" {
			return svc.ProviderID, nil
		}
		if _, ok := svc.Cfg.Provider(providerID); !ok {
			return "", fmt.Errorf("provider %q is not configured", providerID)
		}
		return providerID, nil
	}
	var tokenFile string
	setToken := &cobra.Command{
		Use:   "set [token]",
		Short: "Store an API token",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			id, err := providerOrDefault(svc)
			if err != nil {
				return err
			}
			var token string
			switch {
			case tokenFile != "" && len(args) == 1:
				return fmt.Errorf("use either a token argument or --file, not both")
			case tokenFile != "":
				raw, err := os.ReadFile(config.Expand(tokenFile))
				if err != nil {
					return fmt.Errorf("read token file: %w", err)
				}
				token = string(raw)
			case len(args) == 1:
				token = args[0]
			case term.IsTerminal(int(os.Stdin.Fd())):
				fmt.Fprint(os.Stderr, "Token: ")
				raw, err := term.ReadPassword(int(os.Stdin.Fd()))
				fmt.Fprintln(os.Stderr)
				if err != nil {
					return err
				}
				token = string(raw)
			default:
				line, err := bufio.NewReader(os.Stdin).ReadString('\n')
				if err != nil && line == "" {
					return err
				}
				token = line
			}
			source, err := svc.SetTokenFor(id, strings.TrimSpace(token))
			if err != nil {
				return err
			}
			fmt.Printf("Token stored for %s (%s).\n", id, source)
			return nil
		},
	}
	setToken.Flags().StringVar(&tokenFile, "file", "", "read the token from a file")
	cmd.AddCommand(setToken)
	cmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show where the token comes from",
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			id, err := providerOrDefault(svc)
			if err != nil {
				return err
			}
			token, source, err := svc.TokenFor(id)
			if err != nil {
				return err
			}
			if token == "" {
				if !svc.ProviderNeedsToken(id) {
					fmt.Printf("Provider: %s\nNo token required.\n", id)
					return nil
				}
				fmt.Printf("Provider: %s\nNo token configured.\n", id)
				fmt.Printf("Set one with: aps token set --provider %s\n", id)
				return nil
			}
			fmt.Printf("Provider: %s\n", id)
			fmt.Printf("Source:   %s\n", source)
			fmt.Printf("Token:    %s\n", secret.Mask(token))
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "clear",
		Short: "Remove the stored token",
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			id, err := providerOrDefault(svc)
			if err != nil {
				return err
			}
			if err := svc.ClearTokenFor(id); err != nil {
				return err
			}
			fmt.Printf("Token removed for %s.\n", id)
			return nil
		},
	})
	return cmd
}

func providersCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "providers",
		Short: "List configured providers",
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tLABEL\tBASE URL\tTOKEN\tDEFAULT")
			for _, id := range svc.ProviderIDs() {
				pcfg, _ := svc.Cfg.Provider(id)
				tokenState := "missing"
				if !svc.ProviderNeedsToken(id) {
					tokenState = "not required"
				} else if token, _, err := svc.TokenFor(id); err != nil {
					tokenState = "error"
				} else if token != "" {
					tokenState = "set"
				}
				mark := ""
				if id == svc.Cfg.DefaultProvider {
					mark = "yes"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", id, svc.ProviderLabel(id), pcfg.BaseURL, tokenState, mark)
			}
			return w.Flush()
		},
	}
}

func configCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect or change local configuration",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "path",
		Short: "Print configuration paths",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.LoadOrCreate()
			if err != nil {
				return err
			}
			fmt.Printf("config:      %s\n", config.ConfigPath())
			fmt.Printf("credentials: %s\n", config.CredentialsPath())
			fmt.Printf("profiles:    %s\n", cfg.ProfilesDir)
			fmt.Printf("settings:    %s\n", cfg.SettingsPath)
			fmt.Printf("cache:       %s\n", config.CacheDir())
			fmt.Printf("state:       %s\n", config.StateDir())
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "get [key]",
		Short: "Print configuration values",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.LoadOrCreate()
			if err != nil {
				return err
			}
			if len(args) == 1 {
				value, err := configValue(cfg, args[0])
				if err != nil {
					return err
				}
				fmt.Println(value)
				return nil
			}
			keys := []string{"profilesDir", "settingsPath", "defaultProvider", "modelsCacheTtl"}
			for _, key := range keys {
				value, _ := configValue(cfg, key)
				fmt.Printf("%s=%s\n", key, value)
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "set <key> <value>",
		Short: "Set a configuration value",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.LoadOrCreate()
			if err != nil {
				return err
			}
			switch args[0] {
			case "profilesDir":
				cfg.ProfilesDir = config.Resolve(args[1])
			case "settingsPath":
				cfg.SettingsPath = config.Resolve(args[1])
			case "defaultProvider":
				if _, ok := cfg.Provider(args[1]); !ok {
					return fmt.Errorf("provider %q is not configured", args[1])
				}
				cfg.DefaultProvider = args[1]
			case "modelsCacheTtl":
				if _, err := time.ParseDuration(args[1]); err != nil {
					return fmt.Errorf("invalid duration: %w", err)
				}
				cfg.ModelsCacheTTL = args[1]
			default:
				return fmt.Errorf("unknown key %q", args[0])
			}
			if err := cfg.Save(); err != nil {
				return err
			}
			fmt.Printf("%s=%s\n", args[0], args[1])
			return nil
		},
	})
	return cmd
}

func importCmd() *cobra.Command {
	var name string
	var force bool
	cmd := &cobra.Command{
		Use:   "import [settings.json]",
		Short: "Create a profile from the current settings",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			path := ""
			if len(args) == 1 {
				path = args[0]
			}
			if path == "" {
				path = svc.Cfg.SettingsPath
			}
			env, err := claude.New(config.Expand(path)).Env()
			if err != nil {
				return err
			}
			if name == "" {
				name = "imported"
			}
			models := make(map[string]string, len(profile.EnvKeys))
			for _, key := range profile.EnvKeys {
				models[key] = env[key]
			}
			providerID := svc.ProviderID
			if id, ok := svc.Cfg.ModelProvider(env[profile.BaseURLKey], models); ok {
				providerID = id
			}
			p := profile.New(name, providerID)
			for _, key := range profile.EnvKeys {
				p.Models[key] = env[key]
			}
			if base := strings.TrimSpace(env[profile.BaseURLKey]); base != "" &&
				!config.SameBaseURL(base, svc.ProviderBaseURL(providerID)) {
				p.BaseURL = base
			}
			if err := p.Validate(); err != nil {
				return fmt.Errorf("current settings are missing model values: %w", err)
			}
			if !force {
				if existing, err := svc.Profiles.Find(name); err == nil {
					return fmt.Errorf("profile %q already exists (use --force to overwrite)", existing.Name)
				}
			}
			if err := svc.Profiles.Save(p); err != nil {
				return err
			}
			fmt.Printf("Imported %q from %s\n", p.Name, path)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "imported", "profile name")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing profile")
	return cmd
}

func doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check configuration, settings, token and profiles",
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			issues := 0
			ok := func(format string, a ...any) {
				fmt.Printf("  OK    "+format+"\n", a...)
			}
			warn := func(format string, a ...any) {
				fmt.Printf("  WARN  "+format+"\n", a...)
			}
			bad := func(format string, a ...any) {
				issues++
				fmt.Printf("  FAIL  "+format+"\n", a...)
			}

			fmt.Println("Configuration")
			ok("config file: %s", config.ConfigPath())
			ok("profiles dir: %s", svc.Cfg.ProfilesDir)
			ok("settings file: %s", svc.Cfg.SettingsPath)

			fmt.Println("Providers")
			for _, id := range svc.ProviderIDs() {
				pcfg, _ := svc.Cfg.Provider(id)
				base := pcfg.BaseURL
				if base == "" {
					base = "<no base URL>"
				}
				required := svc.ProviderNeedsToken(id)
				token, source, err := svc.TokenFor(id)
				switch {
				case err != nil:
					bad("%s: %v", id, err)
				case !required:
					ok("%s: %s (no token required)", id, base)
				case token == "":
					warn("%s: %s (no token, run: aps token set --provider %s)", id, base, id)
				default:
					ok("%s: %s (token %s, %s)", id, base, secret.Mask(token), source)
				}
			}

			fmt.Println("Profiles")
			profiles, warnings, err := svc.ListProfiles()
			if err != nil {
				bad("cannot read profiles: %v", err)
			} else {
				ok("%d profile(s)", len(profiles))
				for _, warning := range warnings {
					warn("%s", warning)
				}
				if matches, matchErr := svc.MatchProfiles(profiles); matchErr != nil {
					warn("cannot match profiles: %v", matchErr)
				} else {
					exact, closest := matchSummary(matches)
					switch {
					case len(exact) > 0:
						ok("active profile: %s", strings.Join(exact, ", "))
					case closest != nil && closest.Matched > 0:
						warn("no exact profile match; closest: %s (%d/%d)", closest.Profile.Name, closest.Matched, closest.Total)
					default:
						warn("no profile matches settings.json")
					}
				}
			}
			if leaked := scanForSecrets(svc.Cfg.ProfilesDir); len(leaked) > 0 {
				for _, path := range leaked {
					bad("possible secret in profiles dir: %s", path)
				}
			} else {
				ok("no obvious secrets in profiles dir")
			}

			fmt.Println("Settings")
			current, err := svc.Current()
			if err != nil {
				bad("%v", err)
			} else {
				ok("settings JSON is valid")
				for _, key := range profile.EnvKeys {
					if current[key] == "" {
						warn("%s is empty", key)
					}
				}
				if current[profile.BaseURLKey] == "" {
					warn("%s is empty", profile.BaseURLKey)
				} else {
					ok("%s: %s", profile.BaseURLKey, current[profile.BaseURLKey])
				}
			}

			fmt.Println("Token")
			if svc.Token == "" {
				if !svc.ProviderNeedsToken(svc.ProviderID) {
					ok("%s does not require a token", svc.ProviderID)
				} else {
					bad("no token configured for %s (run: aps token set --provider %s)", svc.ProviderID, svc.ProviderID)
				}
			} else {
				ok("source: %s, token: %s", svc.TokenSource, secret.Mask(svc.Token))
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				models, _, err := svc.Models(ctx, true)
				cancel()
				if err != nil {
					bad("cannot fetch models: %v", err)
				} else {
					ok("API reachable, %d model(s)", len(models))
				}
			}

			if issues > 0 {
				return fmt.Errorf("%d issue(s) found", issues)
			}
			fmt.Println("Everything looks good.")
			return nil
		},
	}
}

func undoCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "undo",
		Short: "Restore the newest settings backup",
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			path, err := svc.Settings.Undo()
			if err != nil {
				return err
			}
			fmt.Printf("Restored %s -> %s\n", path, svc.Cfg.SettingsPath)
			return nil
		},
	}
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println(version)
		},
	}
}

func printDiff(diff []claude.Change) {
	if len(diff) == 0 {
		fmt.Println("No changes.")
		return
	}
	for _, c := range diff {
		old := c.Old
		if old == "" {
			old = "<unset>"
		}
		newValue := c.New
		if newValue == "" {
			newValue = "<unset>"
		}
		if c.Sensitive {
			if old != "<unset>" {
				old = secret.Mask(c.Old)
			}
			if newValue != "<unset>" {
				newValue = secret.Mask(c.New)
			}
		}
		fmt.Printf("~ %s\n    %s -> %s\n", c.Key, old, newValue)
	}
}

func confirm(prompt string) bool {
	fmt.Printf("%s [y/N] ", prompt)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}

func configValue(cfg *config.Config, key string) (string, error) {
	switch key {
	case "profilesDir":
		return cfg.ProfilesDir, nil
	case "settingsPath":
		return cfg.SettingsPath, nil
	case "defaultProvider":
		return cfg.DefaultProvider, nil
	case "modelsCacheTtl":
		return cfg.ModelsCacheTTL, nil
	default:
		return "", fmt.Errorf("unknown key %q", key)
	}
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

func scanForSecrets(dir string) []string {
	var found []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		text := string(data)
		if strings.Contains(text, "oc_sk_") ||
			strings.Contains(text, "ANTHROPIC_AUTH_TOKEN") ||
			strings.Contains(text, "sk-") {
			found = append(found, path)
		}
	}
	return found
}
