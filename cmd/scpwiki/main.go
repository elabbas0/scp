// Command scpwiki runs the wiki and its maintenance tasks.
//
//	scpwiki serve   [-db scp.db] [-addr :8080]
//	scpwiki import  [-db scp.db] [-sets items,tales,goi,hubs] [-limit N] [-cache dir] [-force] [-titles]
//	scpwiki scrape  [-db scp.db] [-kind scp] [-force] slug...
//	scpwiki titles  [-db scp.db]
//	scpwiki user    [-db scp.db] -name NAME [-level N] [-password PW]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/elabbas0/scp/internal/db"
	"github.com/elabbas0/scp/internal/importer"
	"github.com/elabbas0/scp/internal/web"
)

func usage() {
	fmt.Fprintln(os.Stderr, `usage: scpwiki <command> [flags]

commands:
  serve    run the web server
  import   migrate content from the SCP Wiki data dump
  scrape   import single pages directly from scp-wiki.wikidot.com
  titles   refresh article titles from the wiki's series pages
  user     create a user or change a user's clearance level`)
	os.Exit(2)
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	dbPath := fs.String("db", envOr("SCP_DB", "scp.db"), "database file")
	switch cmd {
	case "serve":
		addr := fs.String("addr", envOr("SCP_ADDR", ":8080"), "listen address")
		secure := fs.Bool("secure", os.Getenv("SCP_SECURE") == "1", "mark cookies Secure (serve over HTTPS)")
		proxy := fs.Bool("proxy", os.Getenv("SCP_PROXY") == "1", "trust X-Forwarded-For from a reverse proxy")
		fs.Parse(args)
		d := open(*dbPath)
		defer d.Close()
		s, err := web.New(d)
		if err != nil {
			log.Fatal(err)
		}
		s.Secure, s.TrustProxy = *secure, *proxy
		srv := &http.Server{Addr: *addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second,
			MaxHeaderBytes: 64 << 10}
		go func() {
			log.Printf("serving on %s", *addr)
			if err := srv.ListenAndServe(); err != http.ErrServerClosed {
				log.Fatal(err)
			}
		}()
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
	case "import":
		sets := fs.String("sets", "items,tales,goi,hubs", "comma-separated sets: items, tales, goi, hubs")
		limit := fs.Int("limit", 0, "pages per set (0 = all)")
		cache := fs.String("cache", "", "directory to cache downloaded dump files")
		force := fs.Bool("force", false, "overwrite pages that were edited locally")
		titles := fs.Bool("titles", true, "scrape article titles from the series pages")
		workers := fs.Int("workers", 0, "conversion workers (default: CPU count)")
		fs.Parse(args)
		d := open(*dbPath)
		defer d.Close()
		err := importer.Run(d, importer.Options{Sets: strings.Split(*sets, ","), Limit: *limit, Cache: *cache,
			Force: *force, Titles: *titles, Workers: *workers})
		if err != nil {
			log.Fatal(err)
		}
		d.W.Exec(`INSERT INTO fts(fts) VALUES('optimize')`)
		d.W.Exec(`PRAGMA optimize`)
	case "scrape":
		kind := fs.String("kind", "", "page kind (scp, tale, goi, hub, page); guessed from tags if empty")
		force := fs.Bool("force", false, "overwrite local edits")
		fs.Parse(args)
		d := open(*dbPath)
		defer d.Close()
		for _, slug := range fs.Args() {
			if err := importer.Page(d, slug, *kind, *force); err != nil {
				log.Printf("%s: %v", slug, err)
			} else {
				log.Printf("%s: imported", slug)
			}
		}
	case "titles":
		fs.Parse(args)
		d := open(*dbPath)
		defer d.Close()
		if err := importer.Titles(d); err != nil {
			log.Fatal(err)
		}
	case "user":
		name := fs.String("name", "", "user name")
		lv := fs.Int("level", -1, "clearance level 0-5")
		pw := fs.String("password", "", "password (creates the user if missing)")
		fs.Parse(args)
		d := open(*dbPath)
		defer d.Close()
		u, err := d.UserByName(*name)
		if err != nil {
			if *pw == "" {
				log.Fatalf("no user %q; pass -password to create one", *name)
			}
			if err := web.ValidateNewUser(*name, *pw); err != nil {
				log.Fatal(err)
			}
			if u, err = d.CreateUser(*name, web.HashPassword(*pw)); err != nil {
				log.Fatal(err)
			}
			log.Printf("created %s at level %d", u.Name, u.Level)
		} else if *pw != "" {
			d.SetPassword(u.ID, web.HashPassword(*pw))
			log.Printf("password changed for %s", u.Name)
		}
		if *lv >= 0 && *lv <= 5 {
			d.SetLevel(u.ID, *lv)
			log.Printf("%s is now level %d", u.Name, *lv)
		}
	default:
		usage()
	}
}

func open(path string) *db.DB {
	d, err := db.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	return d
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
