package main

import (
	"context"
	"log"
	"net/http"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"

	"github.com/Cortalo/digitalgarden-backend/internal/config"
	attachmenthandler "github.com/Cortalo/digitalgarden-backend/internal/handler/attachment"
	authhandler "github.com/Cortalo/digitalgarden-backend/internal/handler/auth"
	notehandler "github.com/Cortalo/digitalgarden-backend/internal/handler/note"
	"github.com/Cortalo/digitalgarden-backend/internal/infra/authtoken"
	"github.com/Cortalo/digitalgarden-backend/internal/infra/elasticsearch"
	"github.com/Cortalo/digitalgarden-backend/internal/infra/googleauth"
	"github.com/Cortalo/digitalgarden-backend/internal/infra/postgres"
	"github.com/Cortalo/digitalgarden-backend/internal/infra/supabasestorage"
	attachmentservice "github.com/Cortalo/digitalgarden-backend/internal/service/attachment"
	authservice "github.com/Cortalo/digitalgarden-backend/internal/service/auth"
	noteservice "github.com/Cortalo/digitalgarden-backend/internal/service/note"
	userservice "github.com/Cortalo/digitalgarden-backend/internal/service/user"
)

func main() {
	// No-op in production (Vercel injects env vars directly); fills in
	// DATABASE_URL etc. for local runs.
	_ = godotenv.Load(".env.local")

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	db, err := postgres.New(context.Background(), cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer db.Close()

	r := gin.Default()
	r.Use(cors.New(cors.Config{
		AllowOrigins: []string{cfg.AllowedOrigin},
		AllowMethods: []string{"GET", "POST", "PUT", "DELETE"},
		AllowHeaders: []string{"Content-Type", "Authorization"},
	}))

	r.GET("/api/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "digitalgarden-backend"})
	})

	userService := userservice.NewService(db)

	googleVerifier := googleauth.NewVerifier(cfg.GoogleClientID)
	tokenIssuer := authtoken.NewIssuer(cfg.JWTSecret)
	authService := authservice.NewService(googleVerifier, userService, tokenIssuer)
	authHandler := authhandler.NewHandler(authService)
	r.POST("/api/auth/google", authHandler.Login)
	r.GET("/api/auth/me", authhandler.RequireAuth(tokenIssuer), authhandler.Me)

	storage := supabasestorage.New(cfg.SupabaseURL, cfg.SupabaseServiceKey)
	attachmentService := attachmentservice.NewService(storage, db)
	attachmentHandler := attachmenthandler.NewHandler(attachmentService)
	r.POST("/api/attachments", authhandler.RequireAuth(tokenIssuer), attachmentHandler.Upload)

	searchIndex := elasticsearch.New(cfg.BonsaiURL, cfg.BonsaiAccessKey, cfg.BonsaiAccessSecret)
	noteService := noteservice.NewService(db, userService, attachmentService, searchIndex, searchIndex.IndexNote, searchIndex.DeleteNote)
	noteHandler := notehandler.NewHandler(noteService)
	r.GET("/api/notes", noteHandler.List)
	r.GET("/api/notes/search", noteHandler.Search)
	r.GET("/api/notes/:slug", noteHandler.Get)
	r.GET("/api/notes/:slug/download", noteHandler.Download)
	r.POST("/api/notes", authhandler.RequireAuth(tokenIssuer), noteHandler.Publish)
	r.PUT("/api/notes/:slug", authhandler.RequireAuth(tokenIssuer), noteHandler.Update)
	r.DELETE("/api/notes/:slug", authhandler.RequireAuth(tokenIssuer), noteHandler.Delete)

	// Vercel's Go runtime assigns a port dynamically and proxies to it via
	// the PORT env var — a hardcoded ":8080" is unreachable in that
	// environment. cfg.Port falls back to 8080 for local `go run .`.
	r.Run(":" + cfg.Port)
}
