package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/adminweb"
	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/bot"
	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/config"
	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/p2p"
	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/storage"
	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/telegram"
	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/tron"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	checkTZ := flag.Bool("tz-check", false, "verify TZ bot identity and webhook state without polling or opening a database")
	flag.Parse()
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	if *checkTZ && !cfg.TZServer {
		log.Fatal("-tz-check requires BOT_PLATFORM=tz-server")
	}
	var tg *telegram.Client
	var db *storage.Store
	if cfg.TZServer {
		tg, err = telegram.NewTZClient(cfg.TelegramAPIBase, cfg.TelegramBotToken, cfg.RequestTimeout)
		if err != nil {
			log.Fatal(err)
		}
		checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		me, checkErr := tg.CheckTZ(checkCtx, cfg.TelegramUsername)
		cancel()
		if checkErr != nil {
			log.Fatalf("TZ Bot API: %v", checkErr)
		}
		log.Printf("TZ Bot API verified @%s (ID %d), webhook inactive", me.Username, me.ID)
		if cfg.HostUserID <= 0 || cfg.HostUserID == me.ID {
			log.Fatal("set BOT_HOST_USER_ID to your own TZ user ID")
		}
		if *checkTZ {
			return
		}
		db, err = storage.OpenTZ(ctx, cfg.DatabaseURL, me.ID)
	} else {
		tg = telegram.NewClient(cfg.TelegramAPIBase, cfg.TelegramBotToken, cfg.RequestTimeout)
		db, err = storage.Open(ctx, cfg.DatabaseURL)
	}
	if err != nil {
		log.Fatalf("open storage: %v", err)
	}
	defer db.Close()
	repair, err := db.NormalizeGlobalOperatorHierarchy(ctx, cfg.HostUserID, cfg.DefaultOperatorIDs, time.Now())
	if err != nil {
		log.Fatalf("normalize global operator hierarchy: %v", err)
	}
	if repair.Changed() > 0 {
		log.Printf("global operator hierarchy normalized: primary=%d secondary=%d recovered=%d quarantined=%d env_detached=%d",
			repair.PrimaryNormalized, repair.SecondaryNormalized, repair.Recovered, repair.Quarantined, repair.EnvDetached)
	}
	groupRepair, err := db.NormalizeBroadcastGroupOwnership(ctx, cfg.HostUserID, cfg.DefaultOperatorIDs, time.Now())
	if err != nil {
		log.Fatalf("normalize broadcast group ownership: %v", err)
	}
	if groupRepair.OwnedByPrimary+groupRepair.Environment+groupRepair.Ambiguous > 0 {
		log.Printf("broadcast group ownership normalized: primary=%d environment=%d ambiguous=%d",
			groupRepair.OwnedByPrimary, groupRepair.Environment, groupRepair.Ambiguous)
	}
	var fallbackDB *storage.Store
	if cfg.SharedFallbackEnabled() {
		fallbackDB, err = storage.OpenExisting(ctx, cfg.BotFallbackSharedDatabaseURL)
		if err != nil {
			log.Fatalf("open shared fallback storage: %v", err)
		}
		defer fallbackDB.Close()
		if cfg.BotFallbackInstanceID == "" {
			hostname, _ := os.Hostname()
			cfg.BotFallbackInstanceID = cfg.ChainWatcherBotID + ":" + hostname
		}
	}

	tronClient := tron.NewClient(cfg.TronAPIBase, cfg.TronAPIKey, cfg.RequestTimeout)
	p2pClient := p2p.NewClient(cfg.P2PAPIBase, cfg.P2PFrontAPI, cfg.RequestTimeout)

	app := bot.New(cfg, db, tg, tronClient, p2pClient, fallbackDB)
	if cfg.AdminWebEnabled {
		web := adminweb.New(cfg, db, app)
		go func() {
			if err := web.Run(ctx); err != nil && err != context.Canceled {
				log.Printf("admin web stopped: %v", err)
			}
		}()
	}

	log.Printf("ledger bot go runtime v%s is starting", config.Version)
	if err := app.Run(ctx); err != nil && err != context.Canceled {
		log.Fatalf("bot stopped: %v", err)
	}
}
