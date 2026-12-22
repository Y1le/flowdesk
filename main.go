package main

import (
	"context"
	"flag"
	"github.com/redis/go-redis/v9"
	"log"
	"net/http"
	"os"
	ossignal "os/signal"
	"path/filepath"
	"strings"
	"time"
)

func webHandler(root string) http.Handler {
	fs := http.FileServer(http.Dir(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") || r.URL.Path == "/embed.js" || r.URL.Path == "/brand.svg" {
			fs.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(root, "index.html"))
	})
}
func main() {
	addr := flag.String("addr", "127.0.0.1:8317", "HTTP listen address")
	root := flag.String("web", "web/dist", "compiled Vue files")
	mode := flag.String("mode", "all", "all | api | worker | migrate")
	demo := flag.Bool("sandbox", false, "allow new isolated preview projects on loopback")
	flag.Parse()
	if *demo && !strings.HasPrefix(*addr, "127.0.0.1:") {
		log.Fatal("sandbox requires loopback")
	}
	if os.Getenv("DATABASE_URL") == "" {
		log.Fatal("DATABASE_URL required")
	}
	db, e := connect(os.Getenv("DATABASE_URL"))
	if e != nil {
		log.Fatal("PostgreSQL initialization failed: ", e)
	}
	defer db.Close()
	if *mode == "migrate" {
		return
	}
	opts, e := redis.ParseURL(os.Getenv("REDIS_URL"))
	if e != nil {
		log.Fatal("invalid REDIS_URL")
	}
	cache := redis.NewClient(opts)
	defer cache.Close()
	ctx, stop := ossignal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if cache.Ping(ctx).Err() != nil {
		log.Fatal("Redis unavailable")
	}
	a := &App{db: db, cache: cache, sandbox: *demo}
	if *mode == "worker" {
		a.worker(ctx)
		return
	}
	if *mode == "all" {
		go a.worker(ctx)
	} else if *mode != "api" {
		log.Fatal("invalid mode")
	}
	srv := &http.Server{Addr: *addr, Handler: a.handler(webHandler(*root)), ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 75 * time.Second}
	go func() {
		<-ctx.Done()
		end, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = srv.Shutdown(end)
	}()
	log.Printf("FlowDesk listening on %s (%s)", *addr, *mode)
	if e = srv.ListenAndServe(); e != nil && e != http.ErrServerClosed {
		log.Fatal(e)
	}
}
