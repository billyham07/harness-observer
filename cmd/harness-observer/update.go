package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/billyham07/harness-observer/internal/updater"
)

func runUpdate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	checkOnly := fs.Bool("check", false, "only check GitHub Releases without installing")
	force := fs.Bool("force", false, "install the latest release even if already up to date or running a dev build")
	asJSON := fs.Bool("json", false, "emit status as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	mgr := updater.NewManager(updater.Options{})
	st, err := mgr.Check(ctx)
	if err != nil {
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(st)
		}
		return err
	}

	if *checkOnly || (!st.UpdateAvailable && !*force) {
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(st)
		}
		printUpdateCheckSummary(st)
		return nil
	}

	if !*asJSON {
		fmt.Printf("Updating harness-observer (%s -> %s)...\n", st.CurrentVersion, st.Latest.TagName)
		if st.Latest.AssetName != "" {
			fmt.Printf("Downloading %s...\n", st.Latest.AssetName)
		}
	}

	applied, err := mgr.Apply(ctx, *force)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(applied)
		return err
	}
	if err != nil {
		return err
	}
	fmt.Printf("Updated harness-observer to %s.\n", applied.TargetVersion)
	return nil
}

func printUpdateCheckSummary(st updater.Status) {
	fmt.Printf("current version  %s (%s)\n", st.CurrentVersion, st.Platform)
	if st.Latest == nil {
		fmt.Println("latest release   unknown")
		return
	}
	fmt.Printf("latest release   %s\n", st.Latest.TagName)
	if st.Latest.HTMLURL != "" {
		fmt.Printf("release url      %s\n", st.Latest.HTMLURL)
	}
	switch {
	case st.UpdateAvailable:
		fmt.Printf("status           update available (run \"harness-observer update\" to install %s)\n", st.Latest.TagName)
	case st.IsDevBuild:
		fmt.Printf("status           development build (run \"harness-observer update --force\" to switch to %s)\n", st.Latest.TagName)
	default:
		fmt.Println("status           up to date")
	}
}
