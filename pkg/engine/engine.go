package engine

import (
	"errors"
	"sort"

	"github.com/arturoeanton/go-web-chess/pkg/chess"
)

const (
	// Infinity representa un techo/piso inalcanzable para inicializar Alfa y Beta.
	// No usamos math.MaxInt para evitar overflow si algún día invertimos signos.
	Infinity = 1_000_000

	// MateScore es el valor base de un Jaque Mate.
	// Le sumamos 'depth' restante para que el motor prefiera dar mate en 1 (100.003)
	// antes que dar mate en 3 (100.001), y si está perdido, estire la agonía lo más posible.
	MateScore = 100_000
)

var ErrNoLegalMoves = errors.New("no legal moves available in current position")

// SearchResult devuelve la decisión final del motor junto con métricas para entender qué pensó.
type SearchResult struct {
	UCI          string // Jugada elegida en formato UCI (ej. "e2e4", "e7e8q")
	Score        int    // Evaluación desde el punto de vista global (+ ventaja blanca, - ventaja negra)
	NodesVisited int    // Cuántos tableros futuros analizó antes de decidir
}

// Engine encapsula la configuración del buscador Minimax.
type Engine struct {
	MaxDepth int // Cuántos medios-movimientos (plies) hacia el futuro va a mirar
}

func NewEngine(maxDepth int) *Engine {
	if maxDepth < 1 {
		maxDepth = 1
	}
	return &Engine{MaxDepth: maxDepth}
}

// candidateMove representa una jugada completa lista para probarse en el árbol.
type candidateMove struct {
	from  chess.Position
	to    chess.Position
	promo chess.Piece
	uci   string
}

// FindBestMove es la puerta de entrada (la "raíz" del árbol Minimax).
// Recibe el tablero actual, lo clona para no ensuciar la partida real, y prueba cada jugada legal.
func (e *Engine) FindBestMove(board *chess.Board) (SearchResult, error) {
	// Trabajamos sobre un clon independiente gracias al Clone() seguro que armamos en pkg/chess.
	workBoard := board.Clone()

	moves := generateAllMoves(workBoard)
	if len(moves) == 0 {
		return SearchResult{}, ErrNoLegalMoves
	}

	isWhiteTurn := workBoard.Turn == chess.White
	alpha := -Infinity
	beta := Infinity

	var bestMove candidateMove
	bestScore := -Infinity
	if !isWhiteTurn {
		bestScore = Infinity
	}

	nodes := 0

	for _, mv := range moves {
		// 1. SIMULAR: ejecutamos la jugada en el tablero de trabajo
		_ = workBoard.MovePromote(mv.from, mv.to, mv.promo)

		// 2. EXPLORAR EL FUTURO: bajamos un nivel (MaxDepth - 1) cediéndole el turno al rival
		score := e.minimax(workBoard, e.MaxDepth-1, alpha, beta, &nodes)

		// 3. DESHACER: volvemos exactamente a la foto previa en O(1) gracias a UndoMove()
		_ = workBoard.UndoMove()

		// 4. ELEGIR MEJOR RAMA según quién mueve en la raíz:
		if isWhiteTurn {
			// Blancas quieren el puntaje MÁS ALTO
			if score > bestScore {
				bestScore = score
				bestMove = mv
			}
			if score > alpha {
				alpha = score // Subimos el piso mínimo garantizado para Blancas
			}
		} else {
			// Negras quieren el puntaje MÁS BAJO (más negativo)
			if score < bestScore {
				bestScore = score
				bestMove = mv
			}
			if score < beta {
				beta = score // Bajamos el techo máximo garantizado para Negras
			}
		}
	}

	return SearchResult{
		UCI:          bestMove.uci,
		Score:        bestScore,
		NodesVisited: nodes,
	}, nil
}

// minimax recorre recursivamente el árbol de juego alternando entre Maximizar (Blancas)
// y Minimizar (Negras), cortando ramas inútiles con Poda Alfa-Beta.
func (e *Engine) minimax(b *chess.Board, depth int, alpha int, beta int, nodes *int) int {
	*nodes++

	// --- CASO BASE 1: La partida terminó en esta rama (Mate, Ahogado o Tablas FIDE) ---
	switch b.Status {
	case chess.StatusCheckmate:
		// Si es turno de Blancas y están en mate, ganaron las Negras (-MateScore).
		// Sumamos/restamos 'depth' para premiar los mates cortos: cuanto mayor sea 'depth' sobrante,
		// menos jugadas tardó en dar mate.
		if b.Turn == chess.White {
			return -(MateScore + depth)
		}
		return MateScore + depth

	case chess.StatusStalemate, chess.StatusDraw:
		// Tanto el rey ahogado como triple repetición, 50 movidas o material insuficiente valen 0.
		// Nota: si vas perdiendo por una Dama (-900), un ahogado (0) es una salvación heroica!
		return 0
	}

	// --- CASO BASE 2: Llegamos al límite de profundidad visual ---
	// Como no podemos seguir bajando, evaluamos estáticamente quién está mejor en esta foto.
	if depth == 0 {
		return Evaluate(b)
	}

	moves := generateAllMoves(b)

	// --- CASO RECURSIVO A: Turno de BLANCAS (Jugador Maximizador) ---
	if b.Turn == chess.White {
		maxEval := -Infinity

		for _, mv := range moves {
			_ = b.MovePromote(mv.from, mv.to, mv.promo)
			eval := e.minimax(b, depth-1, alpha, beta, nodes)
			_ = b.UndoMove()

			if eval > maxEval {
				maxEval = eval
			}
			if eval > alpha {
				alpha = eval
			}

			// PODA BETA:
			// Blancas acaban de encontrar una jugada tan buena (alpha >= beta) que Negras,
			// un turno más arriba, JAMÁS van a permitir entrar a esta posición porque ya tenían
			// otra variante mejor asegurada (beta). Seguir mirando otras jugadas blancas acá es perder tiempo.
			if beta <= alpha {
				break
			}
		}
		return maxEval
	}

	// --- CASO RECURSIVO B: Turno de NEGRAS (Jugador Minimizador) ---
	minEval := Infinity

	for _, mv := range moves {
		_ = b.MovePromote(mv.from, mv.to, mv.promo)
		eval := e.minimax(b, depth-1, alpha, beta, nodes)
		_ = b.UndoMove()

		if eval < minEval {
			minEval = eval
		}
		if eval < beta {
			beta = eval
		}

		// PODA ALFA:
		// Negras encontraron una refutación tan fuerte (beta <= alpha) que Blancas,
		// un turno más arriba, jamás elegirán meterse en esta línea. Cortamos el loop.
		if beta <= alpha {
			break
		}
	}
	return minEval
}

// Evaluate calcula el puntaje estático del tablero en centipeones (1 peón = 100).
// Siempre devuelve el balance desde la perspectiva de Blancas:
//
//	> 0 : ventaja blanca
//	< 0 : ventaja negra
//	= 0 : equilibrio
func Evaluate(b *chess.Board) int {
	score := 0

	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			p := b.Squares[r][c]
			if p == nil {
				continue
			}

			// 1. Valor material clásico + 2. Bonus posicional básico (control del centro y avance)
			val := pieceMaterialValue(p) + positionalBonus(p, r, c)

			if p.Color() == chess.White {
				score += val
			} else {
				score -= val
			}
		}
	}

	return score
}

func pieceMaterialValue(p chess.Piece) int {
	switch p.(type) {
	case *chess.Pawn:
		return 100
	case *chess.Knight:
		return 320
	case *chess.Bishop:
		return 330
	case *chess.Rook:
		return 500
	case *chess.Queen:
		return 900
	case *chess.King:
		return 20000
	default:
		return 0
	}
}

// positionalBonus le da "sentido común" ajedrecístico al motor cuando no hay capturas:
// sin esto, en la jugada 1 mover el caballo a la banda (Na3) o al centro (Nf3) le daría igual (0 puntos).
func positionalBonus(p chess.Piece, row, col int) int {
	// Distancia al centro del tablero (columnas/filas 3 y 4 = d4, e4, d5, e5)
	centerDistRow := minInt(absInt(3-row), absInt(4-row))
	centerDistCol := minInt(absInt(3-col), absInt(4-col))
	centrality := 6 - (centerDistRow+centerDistCol)*2 // De +6 en el centro puro a -6 en las esquinas

	switch p.(type) {
	case *chess.Pawn:
		// Premiar peones que avanzan hacia la coronación y peones centrales
		advancement := row
		if p.Color() == chess.Black {
			advancement = 7 - row
		}
		return advancement*5 + centrality*2

	case *chess.Knight, *chess.Bishop:
		// Un caballo en el borde es sombrío ("A knight on the rim is dim"): fuerte premio al centro
		return centrality * 4

	case *chess.Queen:
		return centrality

	default:
		return 0
	}
}

// generateAllMoves recolecta todas las jugadas legales del turno actual y las ordena
// poniendo las CAPTURAS primero.
//
// ¿Por qué ordenamos capturas primero?
// Porque la Poda Alfa-Beta corta muchísimas más ramas si analiza las jugadas fuertes al principio del loop!
// Con este simple sort, a depth=4 revisa ~10x menos nodos dando exactamente la misma respuesta.
func generateAllMoves(b *chess.Board) []candidateMove {
	var moves []candidateMove

	type scoredCandidate struct {
		mv       candidateMove
		priority int
	}
	var scored []scoredCandidate

	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			from := chess.Position{Row: r, Col: c}
			piece := b.Squares[r][c]
			if piece == nil || piece.Color() != b.Turn {
				continue
			}

			_, isPawn := piece.(*chess.Pawn)
			fromStr := sqToString(from)

			for _, to := range b.LegalMoves(from) {
				toStr := sqToString(to)
				target := b.Squares[to.Row][to.Col]

				// Heurística MVV-LVA básica (Most Valuable Victim - Least Valuable Attacker):
				// Comer una Dama (900) con un Peón (100) tiene prioridad máxima.
				prio := 0
				if target != nil {
					prio = 10*pieceMaterialValue(target) - pieceMaterialValue(piece)
				}

				if isPawn && (to.Row == 7 || to.Row == 0) {
					// Expandir las 4 opciones de coronación (Dama primero por prioridad)
					promos := []struct {
						p      chess.Piece
						suffix string
						bonus  int
					}{
						{chess.NewQueen(b.Turn), "q", 900},
						{chess.NewKnight(b.Turn), "n", 320},
						{chess.NewRook(b.Turn), "r", 500},
						{chess.NewBishop(b.Turn), "b", 330},
					}
					for _, pr := range promos {
						scored = append(scored, scoredCandidate{
							mv: candidateMove{
								from:  from,
								to:    to,
								promo: pr.p,
								uci:   fromStr + toStr + pr.suffix,
							},
							priority: prio + pr.bonus,
						})
					}
				} else {
					scored = append(scored, scoredCandidate{
						mv: candidateMove{
							from: from,
							to:   to,
							uci:  fromStr + toStr,
						},
						priority: prio,
					})
				}
			}
		}
	}

	sort.Slice(scored, func(i, j int) bool {
		return scored[i].priority > scored[j].priority
	})

	moves = make([]candidateMove, len(scored))
	for i, s := range scored {
		moves[i] = s.mv
	}
	return moves
}

func sqToString(p chess.Position) string {
	return string([]byte{byte('a' + p.Col), byte('1' + p.Row)})
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
