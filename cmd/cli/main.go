package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/arturoeanton/go-web-chess/pkg/chess"
	"github.com/arturoeanton/go-web-chess/pkg/engine"
)

func main() {
	depthFlag := flag.Int("depth", 4, "Profundidad de búsqueda del Engine (plies)")
	colorFlag := flag.String("color", "white", "Tu color: white o black")
	fenFlag := flag.String("fen", "", "Cargar posición inicial desde un FEN opcional")
	flag.Parse()

	humanColor := chess.White
	if strings.ToLower(*colorFlag) == "black" || strings.ToLower(*colorFlag) == "b" {
		humanColor = chess.Black
	}

	var board *chess.Board
	var err error
	if *fenFlag != "" {
		board, err = chess.LoadFEN(*fenFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error cargando FEN: %v\n", err)
			os.Exit(1)
		}
	} else {
		board = chess.NewBoard()
	}

	eng := engine.NewEngine(*depthFlag)
	reader := bufio.NewReader(os.Stdin)

	fmt.Println("==================================================")
	fmt.Printf(" ♟️  GO-WEB-CHESS CLI | Humano (%s) vs Engine (depth=%d)\n", humanColor, eng.MaxDepth)
	fmt.Println(" Comandos: jugada SAN (e4, Nf3, O-O) o UCI (e2e4)")
	fmt.Println(" Extras:   'moves', 'undo', 'fen', 'pgn', 'depth N', 'quit'")
	fmt.Println("==================================================")

	for {
		printBoard(board, humanColor == chess.Black)
		printStatus(board)

		if isGameOver(board) {
			fmt.Printf("\nPartida finalizada (%s)\nPGN: %s\n", board.Status, board.ExportPGN())
			break
		}

		// --- TURNO DEL ENGINE ---
		if board.Turn != humanColor {
			fmt.Printf("\n🤖 Pensando (depth=%d)...\n", eng.MaxDepth)
			start := time.Now()
			res, err := eng.FindBestMove(board)
			elapsed := time.Since(start)

			if err != nil {
				fmt.Printf("Error del motor: %v\n", err)
				break
			}

			if err := board.MoveUCI(res.UCI); err != nil {
				fmt.Printf("El motor intentó una jugada ilegal (%s): %v\n", res.UCI, err)
				break
			}

			hist := board.SANHistory()
			lastSAN := hist[len(hist)-1]
			nps := int64(float64(res.NodesVisited) / maxFloat(elapsed.Seconds(), 0.000001))

			fmt.Printf("👉 Engine jugó: %s (UCI: %s)\n", lastSAN, res.UCI)
			fmt.Printf("📊 Eval: %s | Nodos: %d | Tiempo: %v | Velocidad: %d nodos/s\n",
				formatScore(res.Score), res.NodesVisited, elapsed.Round(time.Millisecond), nps)
			continue
		}

		// --- TURNO HUMANO ---
		fmt.Printf("\nTu jugada (%s) > ", humanColor)
		line, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		input := strings.TrimSpace(line)
		if input == "" {
			continue
		}

		// Comandos auxiliares
		switch {
		case input == "quit" || input == "exit":
			fmt.Println("¡Hasta la próxima!")
			return

		case input == "fen":
			fmt.Printf("FEN: %s\n", board.ToFEN())
			continue

		case input == "pgn":
			fmt.Printf("PGN: %s\n", board.ExportPGN())
			continue

		case input == "moves":
			legal := board.AllLegalMovesUCI()
			fmt.Println("Jugadas legales disponibles (origen -> destinos):")
			for from, dests := range legal {
				fmt.Printf("  %s: %v\n", from, dests)
			}
			continue

		case input == "undo":
			// Deshacer el turno del motor + el turno humano para volver a tu turno
			if len(board.History) >= 2 {
				_ = board.UndoMove()
				_ = board.UndoMove()
				fmt.Println("↩️  Se deshicieron los últimos 2 medios-movimientos.")
			} else if len(board.History) == 1 {
				_ = board.UndoMove()
				fmt.Println("↩️  Se deshizo el último movimiento.")
			} else {
				fmt.Println("⚠️  No hay jugadas para deshacer.")
			}
			continue

		case strings.HasPrefix(input, "depth "):
			parts := strings.Fields(input)
			if len(parts) == 2 {
				if d, err := strconv.Atoi(parts[1]); err == nil && d >= 1 && d <= 10 {
					eng.MaxDepth = d
					fmt.Printf("⚙️  Profundidad actualizada a %d\n", eng.MaxDepth)
					continue
				}
			}
			fmt.Println("⚠️  Uso: depth <1..10> (ej: depth 5)")
			continue
		}

		// Intentar primero como SAN ("Nf3", "e4", "O-O") y si falla como UCI ("g1f3", "e2e4")
		if err := board.PlaySAN(input); err != nil {
			if errUCI := board.MoveUCI(input); errUCI != nil {
				fmt.Printf("❌ Jugada inválida %q (probá 'e4', 'Nf3' o escribe 'moves' para ver opciones)\n", input)
				continue
			}
		}

		evalStatic := engine.Evaluate(board)
		fmt.Printf("✅ Jugaste %s | Eval estática inmediata: %s\n",
			board.SANHistory()[len(board.History)-1], formatScore(evalStatic))
	}
}

func printBoard(b *chess.Board, flipForBlack bool) {
	fmt.Println()
	if !flipForBlack {
		for r := 7; r >= 0; r-- {
			fmt.Printf(" %d │", r+1)
			for c := 0; c < 8; c++ {
				fmt.Printf(" %s ", pieceSymbol(b.Squares[r][c], r, c))
			}
			fmt.Println()
		}
		fmt.Println("   └────────────────────────")
		fmt.Println("     a  b  c  d  e  f  g  h")
	} else {
		for r := 0; r < 8; r++ {
			fmt.Printf(" %d │", r+1)
			for c := 7; c >= 0; c-- {
				fmt.Printf(" %s ", pieceSymbol(b.Squares[r][c], r, c))
			}
			fmt.Println()
		}
		fmt.Println("   └────────────────────────")
		fmt.Println("     h  g  f  e  d  c  b  a")
	}
}

func pieceSymbol(p chess.Piece, r, c int) string {
	if p == nil {
		if (r+c)%2 == 0 {
			return "·"
		}
		return " "
	}
	isWhite := p.Color() == chess.White
	switch p.(type) {
	case *chess.King:
		if isWhite {
			return "♔"
		}
		return "♚"
	case *chess.Queen:
		if isWhite {
			return "♕"
		}
		return "♛"
	case *chess.Rook:
		if isWhite {
			return "♖"
		}
		return "♜"
	case *chess.Bishop:
		if isWhite {
			return "♗"
		}
		return "♝"
	case *chess.Knight:
		if isWhite {
			return "♘"
		}
		return "♞"
	case *chess.Pawn:
		if isWhite {
			return "♙"
		}
		return "♟"
	default:
		return "?"
	}
}

func printStatus(b *chess.Board) {
	eval := engine.Evaluate(b)
	fmt.Printf(" Estado: %-9s | Turno: %-5s | Eval estática: %s\n",
		b.Status, b.Turn, formatScore(eval))
	if len(b.History) > 0 {
		fmt.Printf(" Historial: %s\n", b.ExportPGN())
	}
}

func formatScore(cp int) string {
	if cp >= engine.MateScore-100 {
		plies := cp - engine.MateScore
		return fmt.Sprintf("+Mate (reste depth=%d)", plies)
	}
	if cp <= -(engine.MateScore - 100) {
		plies := (-cp) - engine.MateScore
		return fmt.Sprintf("-Mate (reste depth=%d)", plies)
	}
	return fmt.Sprintf("%+.2f peones (%+d cp)", float64(cp)/100.0, cp)
}

func isGameOver(b *chess.Board) bool {
	return b.Status == chess.StatusCheckmate ||
		b.Status == chess.StatusStalemate ||
		b.Status == chess.StatusDraw
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
