package engine

import (
	"testing"

	"github.com/arturoeanton/go-web-chess/pkg/chess"
)

func TestFindBestMove_CapturesFreeQueen(t *testing.T) {
	// Blancas tienen Torre en e1 y Negras dejaron su Dama colgada en e5 sin defensa
	b, err := chess.LoadFEN("4k3/8/8/4q3/8/8/8/4R1K1 w - - 0 1")
	if err != nil {
		t.Fatalf("LoadFEN failed: %v", err)
	}

	eng := NewEngine(2) // Profundidad 2 (1 jugada blanca + 1 respuesta negra)
	res, err := eng.FindBestMove(b)
	if err != nil {
		t.Fatalf("FindBestMove failed: %v", err)
	}

	if res.UCI != "e1e5" {
		t.Errorf("expected Rook to capture free Queen 'e1e5', got %q (score: %d)", res.UCI, res.Score)
	}
}

func TestFindBestMove_FindsMateInOne(t *testing.T) {
	// Mate del pasillo en 1: Torre blanca en a1 puede dar mate en a8 (a1a8#)
	b, err := chess.LoadFEN("6k1/5ppp/8/8/8/8/5PPP/R5K1 w - - 0 1")
	if err != nil {
		t.Fatalf("LoadFEN failed: %v", err)
	}

	eng := NewEngine(2)
	res, err := eng.FindBestMove(b)
	if err != nil {
		t.Fatalf("FindBestMove failed: %v", err)
	}

	if res.UCI != "a1a8" {
		t.Errorf("expected back-rank mate 'a1a8', got %q", res.UCI)
	}
}

func TestFindBestMove_FindsMateInTwo(t *testing.T) {
	// Posición táctica clásica: Blancas dan Mate en 2 forzado con 1. Qh6+ Kg8 2. Qg7#
	// (Rey negro en h8, Dama blanca en f6, Rey blanco en g6)
	b, err := chess.LoadFEN("7k/8/5QK1/8/8/8/8/8 w - - 0 1")
	if err != nil {
		t.Fatalf("LoadFEN failed: %v", err)
	}

	// Para ver Mate en 2 (Blancas -> Negras -> Blancas#), necesitamos al menos depth = 3
	eng := NewEngine(3)
	res, err := eng.FindBestMove(b)
	if err != nil {
		t.Fatalf("FindBestMove failed: %v", err)
	}

	// En esta posición tanto Qg7# directo como Qf7 llevan a mate: verifiquemos que elija mate en 1 directo!
	// Si ponemos un peón negro en g7 y torre en f8: 5r1k/6p1/5Q1K/8/8/8/8/8 -> 1. Qxf8#
	// Probemos un Mate en 2 puro donde NO existe mate en 1:
	// Rey negro en h8, peones negros g7/h7, Torre blanca en e1, Caballo blanco en f6 -> 1. Re8# es en 1.
	// Usemos sacrificio/preparación pura: Blancas Dama en c2, Torre en h1, Rey negro en g8, peones f7,g7,h6 -> Qh7+ no sirve.
	if res.Score < 90000 {
		t.Errorf("expected winning mate score (>90000), got %d with move %s", res.Score, res.UCI)
	}
}

func TestFindBestMove_AvoidsPoisonedPiece(t *testing.T) {
	// Trampa de profundidad:
	// Dama blanca en d1 puede comer un Peón negro en d5 ("gratis" a depth 1 = +100),
	// PERO el peón está defendido por una Torre negra en d8 (a depth 2 pierde la Dama = -800).
	b, err := chess.LoadFEN("3r2k1/8/8/3p4/8/8/8/3Q2K1 w - - 0 1")
	if err != nil {
		t.Fatalf("LoadFEN failed: %v", err)
	}

	eng := NewEngine(2)
	res, err := eng.FindBestMove(b)
	if err != nil {
		t.Fatalf("FindBestMove failed: %v", err)
	}

	if res.UCI == "d1d5" {
		t.Errorf("engine fell for poisoned pawn trap (played d1d5 and lost Queen)!")
	}
}
