// Command hiby-sync-cli is the command-line version of hiby-sync, for
// testing and headless use. It shares settings with the GUI.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"hiby-sync/internal/app"
	"hiby-sync/internal/syncer"
)

const usage = `hiby-sync-cli: sync a music folder or Pinchflat playlist to a HiBy player

Usage:
  hiby-sync-cli [-config FILE] devices            list drives that could be the HiBy
  hiby-sync-cli [-config FILE] setup ROOT [NAME]  use the drive at ROOT as the HiBy
  hiby-sync-cli [-config FILE] config             show settings (edit the file to change them)
  hiby-sync-cli [-config FILE] sources            list Pinchflat sources (uses the saved URL/login)
  hiby-sync-cli [-config FILE] sync [-dry-run] [-yes | -keep]

sync flags:
  -dry-run  only show what would change
  -yes      remove songs that left the source without asking
  -keep     never remove songs
`

func main() {
	cfgPath := flag.String("config", "", "settings file (default: the GUI's settings)")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()

	svc, err := app.New(*cfgPath)
	if err != nil {
		fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	args := flag.Args()
	if len(args) == 0 {
		flag.Usage()
		os.Exit(2)
	}
	switch args[0] {
	case "devices":
		cmdDevices(svc)
	case "setup":
		if len(args) < 2 {
			fatal(fmt.Errorf("usage: setup ROOT [NAME]"))
		}
		name := strings.Join(args[2:], " ")
		m, err := svc.SetupDevice(args[1], name)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("Set up %s as %q (id %s)\n", args[1], m.Name, m.ID)
	case "config":
		cfg := svc.Config()
		if cfg.PinchflatPassword != "" {
			cfg.PinchflatPassword = "********"
		}
		b, _ := json.MarshalIndent(cfg, "", "  ")
		fmt.Printf("# %s\n%s\n", svc.ConfigPath(), b)
		for _, p := range cfg.Problems() {
			fmt.Println("TODO:", p)
		}
	case "sources":
		cfg := svc.Config()
		srcs, err := svc.TestPinchflat(ctx, cfg.PinchflatURL, cfg.PinchflatUsername, cfg.PinchflatPassword)
		if err != nil {
			fatal(err)
		}
		for _, s := range srcs {
			fmt.Printf("%5d  %s  %s\n", s.ID, s.Name, s.URL)
		}
	case "sync":
		cmdSync(ctx, svc, args[1:])
	default:
		flag.Usage()
		os.Exit(2)
	}
}

func cmdDevices(svc *app.Service) {
	vols, connected, err := svc.Devices()
	if err != nil {
		fatal(err)
	}
	if len(vols) == 0 {
		fmt.Println("No removable drives found. Is the HiBy plugged in and in USB storage mode?")
	}
	for _, v := range vols {
		tags := []string{}
		if connected != nil && v.Root == connected.Root {
			tags = append(tags, "CONFIGURED")
		} else if v.Marker != nil {
			tags = append(tags, "set up as "+v.Marker.Name)
		}
		if v.LooksHiBy {
			tags = append(tags, "has playlist_data")
		}
		fmt.Printf("%-40s %-12s %-7s %9s free of %-9s %s\n", v.Root, v.Label, v.FSType,
			syncer.HumanBytes(int64(v.FreeBytes)), syncer.HumanBytes(int64(v.TotalBytes)), strings.Join(tags, ", "))
	}
}

func cmdSync(ctx context.Context, svc *app.Service, args []string) {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	dry := fs.Bool("dry-run", false, "")
	yes := fs.Bool("yes", false, "")
	keep := fs.Bool("keep", false, "")
	fs.Parse(args)

	pv, err := svc.Preview(ctx)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("Device: %s -> %s\nSource: %s\n", pv.DeviceName, pv.MusicDir, pv.Source)
	fmt.Printf("%d new, %d to update, %d to remove, %d unchanged. To copy: %s (free: %s)\n",
		len(pv.Add), len(pv.Update), len(pv.Remove), pv.KeepCount, pv.CopySize, pv.FreeSpace)
	for _, s := range pv.Add {
		fmt.Printf("  + %s\n", s.Path)
	}
	for _, s := range pv.Update {
		fmt.Printf("  ~ %s (%s)\n", s.Path, s.Reason)
	}
	for _, s := range pv.Remove {
		fmt.Printf("  - %s\n", s.Path)
	}
	for _, w := range pv.Warnings {
		fmt.Println("warning:", w)
	}
	if pv.RemovalsBlocked {
		fmt.Println("note:", pv.BlockedReason)
	}
	if *dry {
		return
	}

	remove := false
	if len(pv.Remove) > 0 && !pv.RemovalsBlocked && !*keep {
		noun := "these songs"
		if len(pv.Remove) == 1 {
			noun = "this song"
		}
		remove = *yes || confirm(fmt.Sprintf("Remove %s from the device?", noun))
	}

	last := ""
	res, err := svc.Sync(ctx, remove, func(p syncer.Progress) {
		line := ""
		switch p.Stage {
		case syncer.StageCopying:
			pct := 0
			if p.BytesTotal > 0 {
				pct = int(p.BytesDone * 100 / p.BytesTotal)
			}
			line = fmt.Sprintf("[%d/%d %3d%%] %s", p.Index, p.Count, pct, p.Current)
		case syncer.StageRemoving:
			line = fmt.Sprintf("[remove %d/%d] %s", p.Index, p.Count, p.Current)
		case syncer.StagePlaylist:
			line = "writing playlist " + p.Current
		}
		if line != "" && line != last {
			fmt.Printf("\r\033[K%s", line)
			last = line
		}
	})
	fmt.Print("\r\033[K")
	if res != nil {
		fmt.Printf("Added %d, updated %d, removed %d. %d songs on the device.\n", res.Added, res.Updated, res.Removed, res.TotalSongs)
		for _, f := range res.Failed {
			fmt.Printf("  failed: %s: %s\n", f.Title, f.Error)
		}
		if res.PlaylistPath != "" {
			fmt.Println("Playlist:", res.PlaylistPath)
		}
	}
	if err != nil {
		fatal(err)
	}
	if res != nil && len(res.Failed) > 0 {
		os.Exit(1)
	}
}

func confirm(q string) bool {
	fmt.Printf("%s [y/N] ", q)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "y")
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
