package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"

	"omacove/internal/omacove"
)

func main() {
	configPath := flag.String("config", omacove.DefaultConfigPath(), "path of the OmaCove configuration file (~/.config/omacove/config.json)")
	startWalOnly := flag.Bool("wal", false, "open the launcher right at the start")
	checkFile := flag.String("check", "", "check a widget file (the same as: omacove check <file>.jsx)")
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), "OmaCove – menu bar panels, launcher and agents.\n\nFlags:\n")
		flag.PrintDefaults()
		fmt.Fprint(flag.CommandLine.Output(), "\nCommands for agents and scripts: omacove help\n")
	}
	flag.Parse()

	// Commands for coding agents in the panels folder (AGENTS.md): check, vars, log, help.
	// They never migrate the data of 1.x; they only point at the app (legacy.go).
	if *checkFile != "" {
		omacove.MigrateForStart(*configPath, false, os.Stderr)
		os.Exit(omacove.RunCLI(*configPath, []string{"check", *checkFile}, os.Stdout, os.Stderr))
	}
	// Linux: `omacove open …` (Waybar's modules, keys) goes to the running app, or starts it.
	openCmd := runtime.GOOS == "linux" && flag.Arg(0) == "open"
	if flag.NArg() > 0 && !openCmd {
		omacove.MigrateForStart(*configPath, false, os.Stderr)
		os.Exit(omacove.RunCLI(*configPath, flag.Args(), os.Stdout, os.Stderr))
	}
	notices := omacove.MigrateForStart(*configPath, true, os.Stderr) // once: the data of 1.x

	mygo.App.SetName("OmaCove")
	if runtime.GOOS == "linux" && !mygo.App.RequestSingleInstanceLock() {
		return // the running app got the command line
	}
	if mygo.App.Version() == "" {
		mygo.App.SetVersion("dev")
	}

	if !omacove.IsMobile() {
		// Signed auto-updates from GitHub releases (diver80/omacove, see mygo.json "updates").
		// On Android, updates are handled externally (e.g. Obtainium).
		mygo.Use(updater.Plugin)
	}

	appState, err := omacove.NewApp(*configPath)
	if err != nil {
		log.Fatalf("Failed to initialize OmaCove: %v", err)
	}

	omacove.InitLanguage(appState.Config.Language)
	appState.ShowNotices(notices)

	// JSX widgets: the omacove:// pages and the bridge they call (before any window).
	omacove.InstallWidgetEngine(appState)

	// .omacove files opened from Finder (see fileAssociations in mygo.json) go to the import
	mygo.App.OnOpenFile(func(path string) { appState.OpenImportFile(path) })
	mygo.App.OnSecondInstance(func(args []string, _ string) { appState.HandleOpen(args) })

	if !omacove.IsMobile() {
		mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleAbout},
				updater.MenuItem(),
				mygo.Separator(),
				{Role: mygo.RoleHide},
				{Role: mygo.RoleHideOthers},
				{Role: mygo.RoleUnhide},
				mygo.Separator(),
				{Role: mygo.RoleQuit},
			}},
			{Role: mygo.RoleEditMenu},
			{Role: mygo.RoleWindowMenu},
		}))
	}

	mygo.App.WhenReady(func() {
		appState.SyncLanguage()
		winOpts := mygo.WindowOptions{
			Title:    "OmaCove",
			Width:    1320,
			Height:   840,
			StateKey: "omacove-studio-main",
			Content:  ui.View(omacove.Localized(appState.RenderStudioView)),
		}
		if !omacove.IsMobile() {
			winOpts.MinWidth = 980
			winOpts.MinHeight = 640
		}
		studioWin := mygo.NewWindow(winOpts)
		appState.StartDesktopServices(studioWin)
		if *startWalOnly {
			appState.ToggleWalPanel()
		}
		if openCmd {
			appState.HandleOpen(flag.Args())
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
