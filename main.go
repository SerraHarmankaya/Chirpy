package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/SerraHarmankaya/Chirpy/internal/auth"
	"github.com/SerraHarmankaya/Chirpy/internal/database"
	"github.com/SerraHarmankaya/Chirpy/system"
	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
)

type apiConfig struct {
	fileserverHits atomic.Int32
	db             *database.Queries
	dbPlatform     string
	JWTSecret      string
}

func main() {
	godotenv.Load()

	dbURL := os.Getenv("DB_URL")
	dbPlatform := os.Getenv("PLATFORM")
	JWTSecret := os.Getenv("JWT_SECRET")

	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		fmt.Println("Error connecting to the database:", err)
		return
	}
	defer db.Close()

	dbQueries := database.New(db)

	mux := http.ServeMux{}

	apiCfg := apiConfig{
		db:         dbQueries,
		dbPlatform: dbPlatform,
		JWTSecret:  JWTSecret,
	}

	server := &http.Server{
		Addr:    ":8080",
		Handler: &mux,
	}

	fileServer := http.FileServer(http.Dir("./"))

	fileHandler := http.StripPrefix("/app", fileServer)

	mux.Handle("/app/", apiCfg.middlewareMetricsInc(fileHandler))

	mux.HandleFunc("GET /healthz", system.ReadinessHandler)
	mux.HandleFunc("GET /admin/metrics", apiCfg.fileserverHitsHandler)
	mux.HandleFunc("POST /admin/reset", apiCfg.resetFileserverHitsHandler)
	mux.HandleFunc("POST /api/users", apiCfg.createUserHandler)
	mux.HandleFunc("POST /api/chirps", apiCfg.createChirpHandler)
	mux.HandleFunc("GET /api/chirps", apiCfg.getAllChirpsHandler)
	mux.HandleFunc("GET /api/chirps/{chirpID}", apiCfg.getChirpByIDHandler)
	mux.HandleFunc("POST /api/login", apiCfg.loginHandler)
	mux.HandleFunc("POST /api/refresh", apiCfg.refreshHandler)
	mux.HandleFunc("POST /api/revoke", apiCfg.revokeHandler)

	err = server.ListenAndServe()
	if err != nil {
		return
	}
}

func (cfg *apiConfig) middlewareMetricsInc(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg.fileserverHits.Add(1)
		next.ServeHTTP(w, r)
	})
}

func (cfg *apiConfig) fileserverHitsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(fmt.Sprintf("<html>\n  <body>\n    <h1>Welcome, Chirpy Admin</h1>\n    <p>Chirpy has been visited %d times!</p>\n  </body>\n</html>", cfg.fileserverHits.Load())))
}

func (cfg *apiConfig) resetFileserverHitsHandler(w http.ResponseWriter, r *http.Request) {
	if cfg.dbPlatform != "dev" {
		system.RespondWithError(w, http.StatusForbidden, "403 Forbidden")
		return
	}
	if err := cfg.db.DeleteUsers(r.Context()); err != nil {
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to delete users")
		return
	}
	cfg.fileserverHits.Store(0)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
}

type User struct {
	ID           uuid.UUID `json:"id"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	Email        string    `json:"email"`
	Token        string    `json:"token"`
	RefreshToken string    `json:"refresh_token"`
}

type createUserRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (cfg *apiConfig) createUserHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var Usr createUserRequest
	err := json.NewDecoder(r.Body).Decode(&Usr)
	if err != nil {
		system.RespondWithError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	if Usr.Email == "" || Usr.Password == "" {
		system.RespondWithError(w, http.StatusBadRequest, "Email and password are required")
		return
	}

	hashedPassword, err := auth.HashPassword(Usr.Password)
	if err != nil {
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to hash password")
		return
	}

	resp, err := cfg.db.CreateUser(ctx, database.CreateUserParams{
		Email:          Usr.Email,
		HashedPassword: hashedPassword,
	})
	if err != nil {
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to create user")
		return
	}

	response := User{
		ID:        resp.ID,
		CreatedAt: resp.CreatedAt,
		UpdatedAt: resp.UpdatedAt,
		Email:     resp.Email,
	}

	system.RespondWithJSON(w, http.StatusCreated, response)

}

func validateChirp(body string) (string, error) {
	if len(body) > 400 {
		return "", errors.New("Chirp is too long")
	}
	return system.CensorString(body), nil
}

type Chirp struct {
	ID        uuid.UUID `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Body      string    `json:"body"`
	UserID    uuid.UUID `json:"user_id"`
}

func (cfg *apiConfig) createChirpHandler(w http.ResponseWriter, r *http.Request) {

	token, err := auth.GetBearerToken(r.Header)
	if err != nil {
		system.RespondWithError(w, http.StatusUnauthorized, "Missing or invalid Authorization header")
		return
	}

	userID, err := auth.ValidateJWT(token, cfg.JWTSecret)
	if err != nil {
		system.RespondWithError(w, http.StatusUnauthorized, "Invalid or expired token")
		return
	}

	ctx := r.Context()

	var Chrp Chirp
	err = json.NewDecoder(r.Body).Decode(&Chrp)
	if err != nil {
		system.RespondWithError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	cleaned, err := validateChirp(Chrp.Body)
	if err != nil {
		system.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	resp, err := cfg.db.CreateChirp(ctx, database.CreateChirpParams{
		Body:   cleaned,
		UserID: userID,
	})
	if err != nil {
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to create chirp")
		return
	}

	system.RespondWithJSON(w, http.StatusCreated, Chirp{
		ID:        resp.ID,
		CreatedAt: resp.CreatedAt,
		UpdatedAt: resp.UpdatedAt,
		Body:      resp.Body,
		UserID:    resp.UserID,
	})
}

func (cfg *apiConfig) getAllChirpsHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var chirps []Chirp
	resp, err := cfg.db.GetAllChirps(ctx)
	if err != nil {
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to retrieve chirps")
		return
	}

	for _, c := range resp {
		chirps = append(chirps, Chirp{
			ID:        c.ID,
			CreatedAt: c.CreatedAt,
			UpdatedAt: c.UpdatedAt,
			Body:      c.Body,
			UserID:    c.UserID,
		})
	}

	system.RespondWithJSON(w, http.StatusOK, chirps)
}

func (cfg *apiConfig) getChirpByIDHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	ID, err := uuid.Parse(r.PathValue("chirpID"))
	if err != nil {
		system.RespondWithError(w, http.StatusBadRequest, "Invalid chirp ID")
		return
	}

	resp, err := cfg.db.GetChirpByID(ctx, ID)
	if errors.Is(err, sql.ErrNoRows) {
		system.RespondWithError(w, http.StatusNotFound, "Chirp not found")
		return
	}
	if err != nil {
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to retrieve chirp")
		return
	}

	response := Chirp{
		ID:        resp.ID,
		CreatedAt: resp.CreatedAt,
		UpdatedAt: resp.UpdatedAt,
		Body:      resp.Body,
		UserID:    resp.UserID,
	}

	system.RespondWithJSON(w, http.StatusOK, response)

}

type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (cfg *apiConfig) loginHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req LoginRequest
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil {
		system.RespondWithError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	user, err := cfg.db.GetUserByEmail(ctx, req.Email)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			system.RespondWithError(w, http.StatusUnauthorized, "Invalid email or password")
			return
		}
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to retrieve user")
		return
	}

	match, err := auth.CheckPasswordHash(req.Password, user.HashedPassword)
	if err != nil || !match {
		system.RespondWithError(w, http.StatusUnauthorized, "Incorrect email or password")
		return
	}

	JWTToken, err := auth.MakeJWT(user.ID, cfg.JWTSecret, time.Hour)
	if err != nil {
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to generate JWT")
		return
	}

	refreshToken := auth.MakeRefreshToken()

	_, err = cfg.db.CreateRefreshToken(ctx, database.CreateRefreshTokenParams{
		Token:     refreshToken,
		UserID:    user.ID,
		ExpiresAt: time.Now().Add(60 * 24 * time.Hour), // 60 gün
	})
	if err != nil {
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to save refresh token")
		return
	}

	var response = User{
		ID:           user.ID,
		CreatedAt:    user.CreatedAt,
		UpdatedAt:    user.UpdatedAt,
		Email:        user.Email,
		Token:        JWTToken,
		RefreshToken: refreshToken,
	}

	system.RespondWithJSON(w, http.StatusOK, response)

}

func (cfg *apiConfig) refreshHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	refreshToken, err := auth.GetBearerToken(r.Header)
	if err != nil {
		system.RespondWithError(w, http.StatusUnauthorized, "Missing or invalid Authorization header")
		return
	}

	user, err := cfg.db.GetUserFromRefreshToken(ctx, refreshToken)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			system.RespondWithError(w, http.StatusUnauthorized, "Invalid, expired or revoked refresh token")
			return
		}
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to look up refresh token")
		return
	}

	accessToken, err := auth.MakeJWT(user.ID, cfg.JWTSecret, time.Hour)
	if err != nil {
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to generate JWT")
		return
	}

	system.RespondWithJSON(w, http.StatusOK, struct {
		Token string `json:"token"`
	}{Token: accessToken})
}

func (cfg *apiConfig) revokeHandler(w http.ResponseWriter, r *http.Request) {
	refreshToken, err := auth.GetBearerToken(r.Header)
	if err != nil {
		system.RespondWithError(w, http.StatusUnauthorized, "Missing or invalid Authorization header")
		return
	}

	err = cfg.db.RevokeRefreshToken(r.Context(), refreshToken)
	if err != nil {
		system.RespondWithError(w, http.StatusInternalServerError, "Failed to revoke refresh token")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
