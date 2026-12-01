package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/arturoeanton/go-web-chess/pkg/chess"
	"github.com/arturoeanton/go-web-chess/pkg/engine"
	"github.com/gofiber/fiber/v3"
)

//go:embed index.html
var indexHTML []byte

type RoomMode string

const (
	ModeBot RoomMode = "bot" // Humano vs Engine
	ModePvP RoomMode = "pvp" // Humano vs Humano (link compartible)
)

type GameRoom struct {
	mu        sync.Mutex
	ID        string
	CreatedAt time.Time
	UpdatedAt time.Time

	Mode       RoomMode
	board      *chess.Board
	eng        *engine.Engine
	humanColor chess.Color // Usado en ModeBot

	// Tokens de asiento para ModePvP
	whiteToken string
	blackToken string

	// Reloj de ajedrez (autoritativo en servidor)
	HasClock     bool
	InitialMs    int64
	IncrementMs  int64
	WhiteTimeMs  int64
	BlackTimeMs  int64
	ClockRunning bool
	LastTickAt   time.Time
	TimeoutLoser chess.Color // "white" o "black" si cayó la bandera

	// Telemetría del Engine
	lastNodes   int
	lastElapsed int64
	lastNPS     int64
	lastEvalCP  int
}

type RoomSummary struct {
	ID       string      `json:"id"`
	Mode     RoomMode    `json:"mode"`
	Turn     chess.Color `json:"turn"`
	Status   string      `json:"status"`
	Moves    int         `json:"moves"`
	HasClock bool        `json:"hasClock"`
}

type StateResponse struct {
	RoomID       string              `json:"roomId"`
	Mode         RoomMode            `json:"mode"`
	YourRole     string              `json:"yourRole"` // "white", "black", "spectator"
	FEN          string              `json:"fen"`
	Turn         chess.Color         `json:"turn"`
	Status       string              `json:"status"` // incluye "timeout"
	Winner       string              `json:"winner"` // "", "white", "black", "draw"
	Depth        int                 `json:"depth"`
	LegalMoves   map[string][]string `json:"legalMoves"`
	History      []string            `json:"history"`
	PGN          string              `json:"pgn"`
	EvalCP       int                 `json:"evalCp"`
	Nodes        int                 `json:"nodes"`
	TimeMs       int64               `json:"timeMs"`
	NPS          int64               `json:"nps"`
	LastMove     string              `json:"lastMove"`
	HasClock     bool                `json:"hasClock"`
	ClockRunning bool                `json:"clockRunning"`
	WhiteTimeMs  int64               `json:"whiteTimeMs"`
	BlackTimeMs  int64               `json:"blackTimeMs"`
	IncrementMs  int64               `json:"incrementMs"`
	OpenSeats    []string            `json:"openSeats"`
}

type RoomManager struct {
	mu    sync.RWMutex
	rooms map[string]*GameRoom
}

func NewRoomManager() *RoomManager {
	rm := &RoomManager{rooms: make(map[string]*GameRoom)}
	// Limpieza periódica de salas inactivas (>12 horas)
	go func() {
		for range time.Tick(30 * time.Minute) {
			rm.cleanup(12 * time.Hour)
		}
	}()
	return rm
}

func (rm *RoomManager) cleanup(maxIdle time.Duration) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	cutoff := time.Now().Add(-maxIdle)
	for id, r := range rm.rooms {
		r.mu.Lock()
		idle := r.UpdatedAt.Before(cutoff)
		r.mu.Unlock()
		if idle {
			delete(rm.rooms, id)
		}
	}
}

func (rm *RoomManager) createRoom(mode RoomMode, color chess.Color, depth int, minutes int, incrementSec int, fen string) (*GameRoom, error) {
	var b *chess.Board
	var err error
	if fen != "" {
		b, err = chess.LoadFEN(fen)
		if err != nil {
			return nil, err
		}
	} else {
		b = chess.NewBoard()
	}

	if depth < 1 || depth > 8 {
		depth = 4
	}
	initMs := int64(minutes) * 60 * 1000
	incMs := int64(incrementSec) * 1000

	now := time.Now()
	room := &GameRoom{
		ID:          shortID(3), // ej. "a4f9c2"
		CreatedAt:   now,
		UpdatedAt:   now,
		Mode:        mode,
		board:       b,
		eng:         engine.NewEngine(depth),
		humanColor:  color,
		HasClock:    minutes > 0,
		InitialMs:   initMs,
		IncrementMs: incMs,
		WhiteTimeMs: initMs,
		BlackTimeMs: incMs * 0, // igual a initMs abajo
		lastEvalCP:  engine.Evaluate(b),
	}
	room.BlackTimeMs = initMs

	rm.mu.Lock()
	rm.rooms[room.ID] = room
	rm.mu.Unlock()
	return room, nil
}

func (rm *RoomManager) get(id string) *GameRoom {
	rm.mu.RLock()
	defer rm.mu.RUnlock()
	return rm.rooms[id]
}

func (rm *RoomManager) listSummaries() []RoomSummary {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	out := make([]RoomSummary, 0, len(rm.rooms))
	for _, r := range rm.rooms {
		r.mu.Lock()
		r.syncClockLocked()
		out = append(out, RoomSummary{
			ID:       r.ID,
			Mode:     r.Mode,
			Turn:     r.board.Turn,
			Status:   r.effectiveStatusLocked(),
			Moves:    len(r.board.History),
			HasClock: r.HasClock,
		})
		r.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// syncClockLocked descuenta el tiempo transcurrido del jugador en turno y detecta caída de bandera
func (r *GameRoom) syncClockLocked() {
	if !r.HasClock || !r.ClockRunning || r.isFinishedLocked() {
		return
	}
	now := time.Now()
	elapsed := now.Sub(r.LastTickAt).Milliseconds()
	if elapsed <= 0 {
		return
	}
	r.LastTickAt = now

	if r.board.Turn == chess.White {
		r.WhiteTimeMs -= elapsed
		if r.WhiteTimeMs <= 0 {
			r.WhiteTimeMs = 0
			r.TimeoutLoser = chess.White
			r.ClockRunning = false
		}
	} else {
		r.BlackTimeMs -= elapsed
		if r.BlackTimeMs <= 0 {
			r.BlackTimeMs = 0
			r.TimeoutLoser = chess.Black
			r.ClockRunning = false
		}
	}
}

func (r *GameRoom) onMoveCompletedLocked(mover chess.Color) {
	r.UpdatedAt = time.Now()
	if !r.HasClock {
		return
	}
	if r.isFinishedLocked() {
		r.ClockRunning = false
		return
	}
	// El reloj arranca tras completarse el primer movimiento de la partida (estándar online)
	if !r.ClockRunning {
		r.ClockRunning = true
		r.LastTickAt = time.Now()
		return
	}
	// Aplicar incremento Fischer al jugador que acaba de mover
	if mover == chess.White {
		r.WhiteTimeMs += r.IncrementMs
	} else {
		r.BlackTimeMs += r.IncrementMs
	}
	r.LastTickAt = time.Now()
}

func (r *GameRoom) isFinishedLocked() bool {
	if r.TimeoutLoser != "" {
		return true
	}
	return r.board.Status == chess.StatusCheckmate ||
		r.board.Status == chess.StatusStalemate ||
		r.board.Status == chess.StatusDraw
}

func (r *GameRoom) effectiveStatusLocked() string {
	if r.TimeoutLoser != "" {
		return "timeout"
	}
	return string(r.board.Status)
}

func (r *GameRoom) winnerLocked() string {
	if r.TimeoutLoser == chess.White {
		return "black"
	}
	if r.TimeoutLoser == chess.Black {
		return "white"
	}
	switch r.board.Status {
	case chess.StatusCheckmate:
		if r.board.Turn == chess.White {
			return "black"
		}
		return "white"
	case chess.StatusStalemate, chess.StatusDraw:
		return "draw"
	default:
		return ""
	}
}

func (r *GameRoom) roleForTokenLocked(token string) string {
	if r.Mode == ModeBot {
		return string(r.humanColor)
	}
	if token != "" && token == r.whiteToken {
		return "white"
	}
	if token != "" && token == r.blackToken {
		return "black"
	}
	return "spectator"
}

func (r *GameRoom) snapshotLocked(clientToken string) StateResponse {
	r.syncClockLocked()

	lastMove := ""
	if n := len(r.board.History); n > 0 {
		rec := r.board.History[n-1]
		lastMove = sqName(rec.From) + sqName(rec.To)
	}

	legals := map[string][]string{}
	role := r.roleForTokenLocked(clientToken)
	if !r.isFinishedLocked() && role == string(r.board.Turn) {
		legals = r.board.AllLegalMovesUCI()
	}

	var openSeats []string
	if r.Mode == ModePvP {
		if r.whiteToken == "" {
			openSeats = append(openSeats, "white")
		}
		if r.blackToken == "" {
			openSeats = append(openSeats, "black")
		}
	}

	return StateResponse{
		RoomID:       r.ID,
		Mode:         r.Mode,
		YourRole:     role,
		FEN:          r.board.ToFEN(),
		Turn:         r.board.Turn,
		Status:       r.effectiveStatusLocked(),
		Winner:       r.winnerLocked(),
		Depth:        r.eng.MaxDepth,
		LegalMoves:   legals,
		History:      r.board.SANHistory(),
		PGN:          r.board.ExportPGN(),
		EvalCP:       r.lastEvalCP,
		Nodes:        r.lastNodes,
		TimeMs:       r.lastElapsed,
		NPS:          r.lastNPS,
		LastMove:     lastMove,
		HasClock:     r.HasClock,
		ClockRunning: r.ClockRunning,
		WhiteTimeMs:  r.WhiteTimeMs,
		BlackTimeMs:  r.BlackTimeMs,
		IncrementMs:  r.IncrementMs,
		OpenSeats:    openSeats,
	}
}

func shortID(bytesLen int) string {
	b := make([]byte, bytesLen)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func sqName(p chess.Position) string {
	return string([]byte{byte('a' + p.Col), byte('1' + p.Row)})
}

func main() {
	manager := NewRoomManager()
	// Crear una sala inicial por defecto (Blitz 5+2 vs Engine)
	defaultRoom, _ := manager.createRoom(ModeBot, chess.White, 4, 5, 2, "")

	app := fiber.New()

	app.Get("/", func(c fiber.Ctx) error {
		c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
		return c.Send(indexHTML)
	})

	api := app.Group("/api")

	// Listar salas activas
	api.Get("/rooms", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"defaultRoom": defaultRoom.ID,
			"rooms":       manager.listSummaries(),
		})
	})

	// Crear nueva sala (vs Bot o PvP, con reloj configurable)
	api.Post("/rooms", func(c fiber.Ctx) error {
		var req struct {
			Mode         string `json:"mode"`         // "bot" o "pvp"
			Color        string `json:"color"`        // "white" o "black"
			Depth        int    `json:"depth"`        // 1..8
			Minutes      int    `json:"minutes"`      // 0 = sin reloj, 1, 3, 5, 10...
			IncrementSec int    `json:"incrementSec"` // 0, 1, 2, 5...
			FEN          string `json:"fen"`
			ClientToken  string `json:"clientToken"`
		}
		if err := c.Bind().Body(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid payload"})
		}

		mode := ModeBot
		if req.Mode == "pvp" {
			mode = ModePvP
		}
		col := chess.White
		if req.Color == "black" {
			col = chess.Black
		}

		room, err := manager.createRoom(mode, col, req.Depth, req.Minutes, req.IncrementSec, req.FEN)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}

		room.mu.Lock()
		if mode == ModePvP && req.ClientToken != "" {
			if col == chess.White {
				room.whiteToken = req.ClientToken
			} else {
				room.blackToken = req.ClientToken
			}
		}
		resp := room.snapshotLocked(req.ClientToken)
		room.mu.Unlock()

		return c.JSON(resp)
	})

	// Consultar estado de una sala
	api.Get("/rooms/:id/state", func(c fiber.Ctx) error {
		room := manager.get(c.Params("id"))
		if room == nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "room not found"})
		}
		token := c.Query("token")
		room.mu.Lock()
		defer room.mu.Unlock()
		return c.JSON(room.snapshotLocked(token))
	})

	// Tomar asiento disponible en sala PvP
	api.Post("/rooms/:id/join", func(c fiber.Ctx) error {
		room := manager.get(c.Params("id"))
		if room == nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "room not found"})
		}
		var req struct {
			Seat        string `json:"seat"` // "white", "black" o "auto"
			ClientToken string `json:"clientToken"`
		}
		if err := c.Bind().Body(&req); err != nil || req.ClientToken == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "clientToken required"})
		}

		room.mu.Lock()
		defer room.mu.Unlock()

		if room.Mode == ModePvP {
			// Si ya tenía asiento, no duplicar
			if room.whiteToken != req.ClientToken && room.blackToken != req.ClientToken {
				switch req.Seat {
				case "white":
					if room.whiteToken == "" {
						room.whiteToken = req.ClientToken
					}
				case "black":
					if room.blackToken == "" {
						room.blackToken = req.ClientToken
					}
				default:
					if room.whiteToken == "" {
						room.whiteToken = req.ClientToken
					} else if room.blackToken == "" {
						room.blackToken = req.ClientToken
					}
				}
			}
		}
		return c.JSON(room.snapshotLocked(req.ClientToken))
	})

	// Ejecutar jugada humana en la sala
	api.Post("/rooms/:id/move", func(c fiber.Ctx) error {
		room := manager.get(c.Params("id"))
		if room == nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "room not found"})
		}
		var req struct {
			Move        string `json:"move"`
			ClientToken string `json:"clientToken"`
		}
		if err := c.Bind().Body(&req); err != nil || req.Move == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "move required"})
		}

		room.mu.Lock()
		defer room.mu.Unlock()

		// 1. Actualizar reloj ANTES de aceptar la jugada (por si ya había caído la bandera)
		room.syncClockLocked()
		if room.isFinishedLocked() {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "game is already over"})
		}

		// 2. Validar permisos del asiento
		role := room.roleForTokenLocked(req.ClientToken)
		if role != string(room.board.Turn) {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "not your turn or spectator"})
		}

		mover := room.board.Turn
		if err := room.board.MoveUCI(req.Move); err != nil {
			if errSAN := room.board.PlaySAN(req.Move); errSAN != nil {
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
			}
		}

		room.lastEvalCP = engine.Evaluate(room.board)
		room.onMoveCompletedLocked(mover)
		return c.JSON(room.snapshotLocked(req.ClientToken))
	})

	// Ejecutar turno del Engine en salas ModeBot
	api.Post("/rooms/:id/engine-move", func(c fiber.Ctx) error {
		room := manager.get(c.Params("id"))
		if room == nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "room not found"})
		}
		token := c.Query("token")

		room.mu.Lock()
		room.syncClockLocked()
		if room.Mode != ModeBot || room.isFinishedLocked() || room.board.Turn == room.humanColor {
			resp := room.snapshotLocked(token)
			room.mu.Unlock()
			return c.JSON(resp)
		}

		// Clonamos para pensar SIN bloquear el mutex de la sala (así otras pestañas pueden consultar el reloj en vivo!)
		boardCopy := room.board.Clone()
		eng := engine.NewEngine(room.eng.MaxDepth)
		expectedMoveLen := len(room.board.History)
		room.mu.Unlock()

		start := time.Now()
		res, err := eng.FindBestMove(boardCopy)
		elapsed := time.Since(start)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		room.mu.Lock()
		defer room.mu.Unlock()

		// Re-sincronizar reloj tras el tiempo que pensó el bot
		room.syncClockLocked()
		if room.isFinishedLocked() || len(room.board.History) != expectedMoveLen {
			return c.JSON(room.snapshotLocked(token))
		}

		mover := room.board.Turn
		if err := room.board.MoveUCI(res.UCI); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		room.lastNodes = res.NodesVisited
		room.lastElapsed = elapsed.Milliseconds()
		secs := elapsed.Seconds()
		if secs < 0.000001 {
			secs = 0.000001
		}
		room.lastNPS = int64(float64(res.NodesVisited) / secs)
		room.lastEvalCP = res.Score
		room.onMoveCompletedLocked(mover)

		return c.JSON(room.snapshotLocked(token))
	})

	// Cambiar profundidad del Engine en la sala
	api.Post("/rooms/:id/depth", func(c fiber.Ctx) error {
		room := manager.get(c.Params("id"))
		if room == nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "room not found"})
		}
		var req struct {
			Depth       int    `json:"depth"`
			ClientToken string `json:"clientToken"`
		}
		if err := c.Bind().Body(&req); err != nil || req.Depth < 1 || req.Depth > 8 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "depth must be 1..8"})
		}
		room.mu.Lock()
		room.eng.MaxDepth = req.Depth
		resp := room.snapshotLocked(req.ClientToken)
		room.mu.Unlock()
		return c.JSON(resp)
	})

	// Deshacer jugada (habilitado en salas vs Engine)
	api.Post("/rooms/:id/undo", func(c fiber.Ctx) error {
		room := manager.get(c.Params("id"))
		if room == nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "room not found"})
		}
		var req struct {
			ClientToken string `json:"clientToken"`
		}
		_ = c.Bind().Body(&req)

		room.mu.Lock()
		defer room.mu.Unlock()

		if room.Mode == ModeBot && room.TimeoutLoser == "" {
			if len(room.board.History) >= 2 && room.board.Turn == room.humanColor {
				_ = room.board.UndoMove()
				_ = room.board.UndoMove()
			} else if len(room.board.History) >= 1 {
				_ = room.board.UndoMove()
			}
			room.LastTickAt = time.Now()
			room.lastEvalCP = engine.Evaluate(room.board)
		}
		return c.JSON(room.snapshotLocked(req.ClientToken))
	})

	log.Println("♟️  Go-Web-Chess (Multi-Sala + Reloj) en http://localhost:3000")
	log.Fatal(app.Listen(":3000"))
}
