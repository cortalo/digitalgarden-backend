// Command reparse regenerates every published note's parsed_tree from its
// raw_markdown with the current parser.
//
// parsed_tree is computed once at publish time and served as-is (see
// CLAUDE.md), so a parser change — a new node type, a bug fix — only
// reaches notes published after it. Run this after deploying one:
//
//	go run ./cmd/reparse                  # dry run: list which notes would change
//	go run ./cmd/reparse -apply           # write them
//	go run ./cmd/reparse -only slug ...   # just one note
//
// A new node type only renders once the frontend knows it: deploy the
// frontend side of a parser change before running with -apply, or the
// rewritten notes show "[unsupported node]" markers in the meantime.
//
// It reads the same environment as the server (.env.local locally) and
// writes to whatever database DATABASE_URL points at. See
// noteservice.Service.Reparse for exactly what is and isn't rewritten.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"

	"github.com/joho/godotenv"

	"github.com/Cortalo/digitalgarden-backend/internal/config"
	"github.com/Cortalo/digitalgarden-backend/internal/infra/elasticsearch"
	"github.com/Cortalo/digitalgarden-backend/internal/infra/postgres"
	"github.com/Cortalo/digitalgarden-backend/internal/infra/supabasestorage"
	attachmentservice "github.com/Cortalo/digitalgarden-backend/internal/service/attachment"
	noteservice "github.com/Cortalo/digitalgarden-backend/internal/service/note"
	userservice "github.com/Cortalo/digitalgarden-backend/internal/service/user"
)

func main() {
	apply := flag.Bool("apply", false, "write the regenerated trees (default: dry run)")
	only := flag.String("only", "", "reparse just the note with this slug")
	flag.Parse()

	_ = godotenv.Load(".env.local")
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	ctx := context.Background()
	db, err := postgres.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer db.Close()

	storage := supabasestorage.New(cfg.SupabaseURL, cfg.SupabaseServiceKey)
	searchIndex := elasticsearch.New(cfg.BonsaiURL, cfg.BonsaiAccessKey, cfg.BonsaiAccessSecret)
	notes := noteservice.NewService(db, userservice.NewService(db), attachmentservice.NewService(storage, db), searchIndex, searchIndex.IndexNote, searchIndex.DeleteNote)

	slugs := []string{*only}
	if *only == "" {
		slugs, err = notes.ListAllSlugs(ctx)
		if err != nil {
			log.Fatalf("list notes: %v", err)
		}
	}

	var changed, failed int
	for _, slug := range slugs {
		c, err := notes.Reparse(ctx, slug, *apply)
		switch {
		case err != nil:
			failed++
			fmt.Printf("FAILED     %s: %v\n", slug, err)
		case c:
			changed++
			fmt.Printf("changed    %s\n", slug)
		default:
			fmt.Printf("unchanged  %s\n", slug)
		}
	}

	verb := "would change"
	if *apply {
		verb = "changed"
	}
	fmt.Printf("\n%d notes: %s %d, failed %d\n", len(slugs), verb, changed, failed)
	if failed > 0 {
		log.Fatal("some notes failed")
	}
}
