package main

import (
	_ "embed"
	"log"
	"sync"
	"time"

	"github.com/arturoeanton/go-web-chess/pkg/chess"
	"github.com/arturoeanton/go-web-chess/pkg/engine"
	"github.com/gofiber/fiber/v3"
)

//go:embed index.html
var indexHTML []byte

type GameSession struct {
	mu          sync.Mutex
	board       *chess.Board
	eng         *engine.Engine
	humanColor  chess.Color
	lastNodes   int
	lastElapsed int64
	lastNPS     int64
	lastBotMove string
}

type StateResponse struct {
	FEN        string              `json:"fen"`
	Turn       chess.Color         `json:"turn"`
	Status     chess.GameStatus    `json:"status"`
	HumanColor chess.Color         `json:"humanColor"`
	Depth      int                 `json:"depth"`
	LegalMoves map[string][]string `json:"legalMoves"`
	History    []string            `json:"history"`
	PGN        string              `json:"pgn"`
	EvalCP     int                 `json:"evalCp"`
	Nodes      int                 `json:"nodes"`
	TimeMs     int64               `json:"timeMs"`
	NPS        int64               `json:"nps"`
	LastMove   string              `json:"lastMove"`
}

func (s *GameSession) snapshot() StateResponse {
	lastMove := ""
	if n := len(s.board.History); n > 0 {
		rec := s.board.History[n-1]
		lastMove = sqName(rec.From) + sqName(rec.To)
	}

	return StateResponse{
		FEN:        s.board.ToFEN(),
		Turn:       s.board.Turn,
		Status:     s.board.Status,
		HumanColor: s.humanColor,
		Depth:      s.eng.MaxDepth,
		LegalMoves: s.board.AllLegalMovesUCI(),
		History:    s.board.SANHistory(),
		PGN:        s.board.ExportPGN(),
		EvalCP:     engine.Evaluate(s.board),
		Nodes:      s.lastNodes,
		TimeMs:     s.lastElapsed,
		NPS:        s.lastNPS,
		LastMove:   lastMove,
	}
}

func sqName(p chess.Position) string {
	return string([]byte{byte('a' + p.Col), byte('1' + p.Row)})
}

func main() {
	session := &GameSession{
		board:      chess.NewBoard(),
		eng:        engine.NewEngine(4),
		humanColor: chess.White,
	}

	app := fiber.New()

	// Servir SPA embebida
	app.Get("/", func(c fiber.Ctx) error {
		c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
		return c.Send(indexHTML)
	})

	api := app.Group("/api")

	// Estado actual del tablero
	api.Get("/state", func(c fiber.Ctx) error {
		session.mu.Lock()
		defer session.mu.Unlock()
		return c.JSON(session.snapshot())
	})

	// Nueva partida / cambiar color o profundidad
	api.Post("/new", func(c fiber.Ctx) error {
		var req struct {
			Color string `json:"color"`
			Depth int    `json:"depth"`
			FEN   string `json:"fen"`
		}
		if err := c.Bind().Body(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid payload"})
		}

		session.mu.Lock()
		defer session.mu.Unlock()

		if req.FEN != "" {
			b, err := chess.LoadFEN(req.FEN)
			if err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
			}
			session.board = b
		} else {
			session.board = chess.NewBoard()
		}

		if req.Color == "black" {
			session.humanColor = chess.Black
		} else {
			session.humanColor = chess.White
		}
		if req.Depth >= 1 && req.Depth <= 8 {
			session.eng.MaxDepth = req.Depth
		}
		session.lastNodes, session.lastElapsed, session.lastNPS = 0, 0, 0

		return c.JSON(session.snapshot())
	})

	// Cambiar profundidad en caliente durante la partida
	api.Post("/depth", func(c fiber.Ctx) error {
		var req struct {
			Depth int `json:"depth"`
		}
		if err := c.Bind().Body(&req); err != nil || req.Depth < 1 || req.Depth > 8 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "depth must be 1..8"})
		}
		session.mu.Lock()
		session.eng.MaxDepth = req.Depth
		resp := session.snapshot()
		session.mu.Unlock()
		return c.JSON(resp)
	})

	// Ejecutar jugada humana (UCI como "e2e4" o "e7e8q", o SAN como "Nf3")
	api.Post("/move", func(c fiber.Ctx) error {
		var req struct {
			Move string `json:"move"`
		}
		if err := c.Bind().Body(&req); err != nil || req.Move == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "move required"})
		}

		session.mu.Lock()
		defer session.mu.Unlock()

		if err := session.board.MoveUCI(req.Move); err != nil {
			if errSAN := session.board.PlaySAN(req.Move); errSAN != nil {
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
			}
		}
		return c.JSON(session.snapshot())
	})

	// Pedir que el Engine juegue su turno
	api.Post("/engine-move", func(c fiber.Ctx) error {
		session.mu.Lock()
		defer session.mu.Unlock()

		if session.board.Status == chess.StatusCheckmate ||
			session.board.Status == chess.StatusStalemate ||
			session.board.Status == chess.StatusDraw {
			return c.JSON(session.snapshot())
		}

		start := time.Now()
		res, err := session.eng.FindBestMove(session.board)
		elapsed := time.Since(start)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		if err := session.board.MoveUCI(res.UCI); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}

		session.lastNodes = res.NodesVisited
		session.lastElapsed = elapsed.Milliseconds()
		secs := elapsed.Seconds()
		if secs < 0.000001 {
			secs = 0.000001
		}
		session.lastNPS = int64(float64(res.NodesVisited) / secs)
		session.lastBotMove = res.UCI

		resp := session.snapshot()
		resp.EvalCP = res.Score // Mostrar evaluación profunda del Minimax
		return c.JSON(resp)
	})

	// Deshacer turno completo (jugada del bot + jugada humana)
	api.Post("/undo", func(c fiber.Ctx) error {
		session.mu.Lock()
		defer session.mu.Unlock()

		if len(session.board.History) >= 2 && session.board.Turn == session.humanColor {
			_ = session.board.UndoMove()
			_ = session.board.UndoMove()
		} else if len(session.board.History) >= 1 {
			_ = session.board.UndoMove()
		}
		return c.JSON(session.snapshot())
	})

	log.Println("♟️  Go-Web-Chess corriendo en http://localhost:3000")
	log.Fatal(app.Listen(":3000"))
}
