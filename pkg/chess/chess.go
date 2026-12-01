package chess

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type Color string

const (
	White Color = "white"
	Black Color = "black"
)

var (
	ErrInvalidMove  = errors.New("invalid move")
	ErrWrongTurn    = errors.New("not this player's turn")
	ErrNoPiece      = errors.New("no piece at source position")
	ErrGameOver     = errors.New("game is already over")
	ErrInvalidFEN   = errors.New("invalid FEN string")
	ErrInvalidPGN   = errors.New("invalid PGN string")
	ErrNoMoveToUndo = errors.New("no move to undo")
)

type Position struct {
	Row, Col int
}

func (p Position) InBounds() bool {
	return p.Row >= 0 && p.Row <= 7 && p.Col >= 0 && p.Col <= 7
}

type Piece interface {
	Color() Color
	GetCandidateMoves(pos Position, b *Board) []Position
}

type basePiece struct {
	color Color
}

func (p basePiece) Color() Color { return p.color }

type CastlingRights struct {
	WhiteKingSide  bool
	WhiteQueenSide bool
	BlackKingSide  bool
	BlackQueenSide bool
}

type GameStatus string

const (
	StatusActive    GameStatus = "active"
	StatusCheck     GameStatus = "check"
	StatusCheckmate GameStatus = "checkmate"
	StatusStalemate GameStatus = "stalemate"
	StatusDraw      GameStatus = "draw"
)

type MoveRecord struct {
	From      Position
	To        Position
	Piece     Piece
	Captured  Piece
	Promotion Piece
	SAN       string

	// Snapshot privado para UndoMove exacto
	wasEnPassantCapture bool
	prevCastling        CastlingRights
	prevEnPassantTarget Position
	prevHasEnPassant    bool
	prevHalfMoveClock   int
	prevFullMoveNumber  int
	prevStatus          GameStatus
}

type Board struct {
	Squares         [8][8]Piece
	Turn            Color
	Status          GameStatus
	Castling        CastlingRights
	EnPassantTarget Position
	HasEnPassant    bool
	HalfMoveClock   int
	FullMoveNumber  int
	History         []MoveRecord
	positionHistory []string
}

// Clone crea una copia profunda e independiente del tablero (segura para UndoMove + branching en IA)
func (b *Board) Clone() *Board {
	cp := *b
	cp.History = slices.Clone(b.History)
	cp.positionHistory = slices.Clone(b.positionHistory)
	return &cp
}

func (b *Board) isGameOver() bool {
	return b.Status == StatusCheckmate || b.Status == StatusStalemate || b.Status == StatusDraw
}

// Move delega en MovePromote con promoción por defecto (nil -> Queen)
func (b *Board) Move(from, to Position) error {
	return b.MovePromote(from, to, nil)
}

// MovePromote ejecuta cualquier jugada incluyendo elección de pieza al coronar
func (b *Board) MovePromote(from, to Position, promo Piece) error {
	if b.isGameOver() {
		return ErrGameOver
	}
	if !from.InBounds() || !to.InBounds() {
		return ErrInvalidMove
	}

	piece := b.Squares[from.Row][from.Col]
	if piece == nil {
		return ErrNoPiece
	}
	if piece.Color() != b.Turn {
		return ErrWrongTurn
	}

	valid := false
	for _, move := range piece.GetCandidateMoves(from, b) {
		if move == to {
			valid = true
			break
		}
	}
	if !valid {
		return ErrInvalidMove
	}

	_, isPawn := piece.(*Pawn)
	isPromotionRow := isPawn && (to.Row == 7 || to.Row == 0)
	if promo != nil {
		if !isPromotionRow || promo.Color() != piece.Color() {
			return ErrInvalidMove
		}
		switch promo.(type) {
		case *Queen, *Rook, *Bishop, *Knight:
		default:
			return ErrInvalidMove
		}
	}

	if b.wouldLeaveInCheck(from, to, piece.Color()) {
		return ErrInvalidMove
	}

	// Si el tablero se instanció a mano sin NewBoard/LoadFEN, registrar foto previa antes de mover
	if len(b.positionHistory) == 0 {
		b.positionHistory = append(b.positionHistory, b.positionKey())
	}
	if b.FullMoveNumber == 0 {
		b.FullMoveNumber = 1
	}

	// Capturar estado previo y pieza comida ANTES de mutar el tablero
	prevCastling := b.Castling
	prevEPTarget := b.EnPassantTarget
	prevHasEP := b.HasEnPassant
	prevHalfMove := b.HalfMoveClock
	prevFullMove := b.FullMoveNumber
	prevStatus := b.Status

	wasEPCapture := isPawn && b.HasEnPassant && to == b.EnPassantTarget
	captured := b.Squares[to.Row][to.Col]
	if wasEPCapture {
		captured = b.Squares[from.Row][to.Col]
	}
	actualPromo := promo
	if isPromotionRow && actualPromo == nil {
		actualPromo = NewQueen(piece.Color())
	}
	sanBase := b.formatSANBeforeMove(from, to, piece, captured != nil, actualPromo)

	// Aplicar movimiento y actualizar banderas
	b.applyRawMove(from, to, promo)
	b.updateCastlingRights(from, to, piece)
	b.updateEnPassantState(from, to, isPawn)

	// Reloj de 50 movimientos y contador de jugadas completas
	if isPawn || captured != nil {
		b.HalfMoveClock = 0
	} else {
		b.HalfMoveClock++
	}
	if b.Turn == Black {
		b.FullMoveNumber++
	}

	b.Turn = opponent(b.Turn)
	b.positionHistory = append(b.positionHistory, b.positionKey())
	b.UpdateState()

	switch b.Status {
	case StatusCheckmate:
		sanBase += "#"
	case StatusCheck:
		sanBase += "+"
	}

	b.History = append(b.History, MoveRecord{
		From:                from,
		To:                  to,
		Piece:               piece,
		Captured:            captured,
		Promotion:           actualPromo,
		SAN:                 sanBase,
		wasEnPassantCapture: wasEPCapture,
		prevCastling:        prevCastling,
		prevEnPassantTarget: prevEPTarget,
		prevHasEnPassant:    prevHasEP,
		prevHalfMoveClock:   prevHalfMove,
		prevFullMoveNumber:  prevFullMove,
		prevStatus:          prevStatus,
	})
	return nil
}

func (b *Board) applyRawMove(from, to Position, promo Piece) {
	piece := b.Squares[from.Row][from.Col]

	if _, isPawn := piece.(*Pawn); isPawn && b.HasEnPassant && to == b.EnPassantTarget {
		b.Squares[from.Row][to.Col] = nil
	}

	if _, isKing := piece.(*King); isKing && abs(to.Col-from.Col) == 2 {
		if to.Col == 6 {
			b.Squares[from.Row][5] = b.Squares[from.Row][7]
			b.Squares[from.Row][7] = nil
		} else if to.Col == 2 {
			b.Squares[from.Row][3] = b.Squares[from.Row][0]
			b.Squares[from.Row][0] = nil
		}
	}

	if _, isPawn := piece.(*Pawn); isPawn && (to.Row == 7 || to.Row == 0) {
		if promo != nil {
			piece = promo
		} else {
			piece = NewQueen(piece.Color())
		}
	}

	b.Squares[to.Row][to.Col] = piece
	b.Squares[from.Row][from.Col] = nil
}

func (b *Board) updateCastlingRights(from, to Position, moved Piece) {
	if _, isKing := moved.(*King); isKing {
		if moved.Color() == White {
			b.Castling.WhiteKingSide, b.Castling.WhiteQueenSide = false, false
		} else {
			b.Castling.BlackKingSide, b.Castling.BlackQueenSide = false, false
		}
	}

	checkCorner := func(p Position) {
		switch p {
		case Position{0, 0}:
			b.Castling.WhiteQueenSide = false
		case Position{0, 7}:
			b.Castling.WhiteKingSide = false
		case Position{7, 0}:
			b.Castling.BlackQueenSide = false
		case Position{7, 7}:
			b.Castling.BlackKingSide = false
		}
	}
	checkCorner(from)
	checkCorner(to)
}

func (b *Board) updateEnPassantState(from, to Position, isPawn bool) {
	if isPawn && abs(to.Row-from.Row) == 2 {
		b.EnPassantTarget = Position{Row: (from.Row + to.Row) / 2, Col: from.Col}
		b.HasEnPassant = true
		return
	}
	b.HasEnPassant = false
}

func (b *Board) UpdateState() {
	inCheck := b.IsInCheck(b.Turn)
	hasMoves := b.HasAnyLegalMove(b.Turn)

	// Jaque mate y ahogado tienen prioridad sobre las reglas de tablas por conteo
	if inCheck && !hasMoves {
		b.Status = StatusCheckmate
		return
	}
	if !inCheck && !hasMoves {
		b.Status = StatusStalemate
		return
	}

	// Las 3 reglas FIDE de tablas automáticas
	if b.HalfMoveClock >= 100 || b.isThreefoldRepetition() || b.HasInsufficientMaterial() {
		b.Status = StatusDraw
		return
	}

	if inCheck {
		b.Status = StatusCheck
	} else {
		b.Status = StatusActive
	}
}

func (b *Board) isThreefoldRepetition() bool {
	if len(b.positionHistory) < 5 {
		return false
	}
	current := b.positionKey()
	count := 0
	for _, key := range b.positionHistory {
		if key == current {
			count++
			if count >= 3 {
				return true
			}
		}
	}
	return false
}

// HasInsufficientMaterial detecta K vs K, K+N vs K, K+B vs K y K+B vs K+B del mismo color de casilla
func (b *Board) HasInsufficientMaterial() bool {
	knights := 0
	var bishopSquareColors []int

	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			p := b.Squares[r][c]
			if p == nil {
				continue
			}
			switch p.(type) {
			case *King:
				continue
			case *Pawn, *Rook, *Queen:
				return false
			case *Knight:
				knights++
			case *Bishop:
				bishopSquareColors = append(bishopSquareColors, (r+c)%2)
			}
		}
	}

	totalMinors := knights + len(bishopSquareColors)
	if totalMinors <= 1 {
		return true // K vs K, K+N vs K o K+B vs K
	}
	if knights == 0 && len(bishopSquareColors) >= 2 {
		firstColor := bishopSquareColors[0]
		for _, sqColor := range bishopSquareColors[1:] {
			if sqColor != firstColor {
				return false
			}
		}
		return true // Todos los alfiles corren por el mismo color de casilla
	}
	return false
}

// slidingMoves centraliza el desplazamiento lineal para Dama, Torre y Alfil
func (b *Board) slidingMoves(from Position, color Color, dirs [][2]int) []Position {
	var moves []Position
	for _, dir := range dirs {
		for i := 1; i < 8; i++ {
			next := Position{Row: from.Row + dir[0]*i, Col: from.Col + dir[1]*i}
			if !next.InBounds() {
				break
			}
			target := b.Squares[next.Row][next.Col]
			if target == nil {
				moves = append(moves, next)
				continue
			}
			if target.Color() != color {
				moves = append(moves, next)
			}
			break
		}
	}
	return moves
}

// steppingMoves centraliza los saltos de 1 paso para Rey y Caballo (DRY)
func (b *Board) steppingMoves(from Position, color Color, offsets [][2]int) []Position {
	var moves []Position
	for _, off := range offsets {
		next := Position{Row: from.Row + off[0], Col: from.Col + off[1]}
		if !next.InBounds() {
			continue
		}
		target := b.Squares[next.Row][next.Col]
		if target == nil || target.Color() != color {
			moves = append(moves, next)
		}
	}
	return moves
}

// LegalMoves devuelve todas las casillas destino 100% legales para la pieza en 'from'
func (b *Board) LegalMoves(from Position) []Position {
	if b.isGameOver() || !from.InBounds() {
		return nil
	}
	piece := b.Squares[from.Row][from.Col]
	if piece == nil || piece.Color() != b.Turn {
		return nil
	}

	var legal []Position
	for _, to := range piece.GetCandidateMoves(from, b) {
		if !b.wouldLeaveInCheck(from, to, piece.Color()) {
			legal = append(legal, to)
		}
	}
	return legal
}

// AllLegalMovesUCI devuelve un mapa origen -> destinos algebraicos (ej. "e2": ["e3", "e4"]) listo para JSON/UI
func (b *Board) AllLegalMovesUCI() map[string][]string {
	result := make(map[string][]string)
	if b.isGameOver() {
		return result
	}

	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			from := Position{Row: r, Col: c}
			targets := b.LegalMoves(from)
			if len(targets) == 0 {
				continue
			}
			fromKey := posToAlgebraic(from)
			dests := make([]string, len(targets))
			for i, to := range targets {
				dests[i] = posToAlgebraic(to)
			}
			result[fromKey] = dests
		}
	}
	return result
}

// MoveUCI ejecuta una jugada en formato UCI de interfaz (ej. "e2e4", "e1g1", "e7e8q", "e7e8n")
func (b *Board) MoveUCI(uci string) error {
	clean := strings.ToLower(strings.TrimSpace(uci))
	if len(clean) != 4 && len(clean) != 5 {
		return ErrInvalidMove
	}

	from, okFrom := parseAlgebraicSquare(clean[0:2])
	to, okTo := parseAlgebraicSquare(clean[2:4])
	if !okFrom || !okTo {
		return ErrInvalidMove
	}

	var promo Piece
	if len(clean) == 5 {
		switch clean[4] {
		case 'q':
			promo = NewQueen(b.Turn)
		case 'r':
			promo = NewRook(b.Turn)
		case 'b':
			promo = NewBishop(b.Turn)
		case 'n':
			promo = NewKnight(b.Turn)
		default:
			return ErrInvalidMove
		}
	}

	return b.MovePromote(from, to, promo)
}

// UndoMove revierte la última jugada restaurando piezas, enroques, captura al paso, relojes y estado
func (b *Board) UndoMove() error {
	if len(b.History) == 0 {
		return ErrNoMoveToUndo
	}

	lastIdx := len(b.History) - 1
	rec := b.History[lastIdx]
	b.History = b.History[:lastIdx]

	if len(b.positionHistory) > 0 {
		b.positionHistory = b.positionHistory[:len(b.positionHistory)-1]
	}

	// 1. Devolver la pieza original a 'From' (si hubo coronación, rec.Piece sigue siendo el *Pawn original)
	b.Squares[rec.From.Row][rec.From.Col] = rec.Piece
	b.Squares[rec.To.Row][rec.To.Col] = nil

	// 2. Restaurar pieza capturada (en su fila lateral si fue al paso, o en 'To' si fue normal)
	if rec.wasEnPassantCapture {
		b.Squares[rec.From.Row][rec.To.Col] = rec.Captured
	} else {
		b.Squares[rec.To.Row][rec.To.Col] = rec.Captured
	}

	// 3. Si fue enroque, devolver la Torre a su esquina original
	if _, isKing := rec.Piece.(*King); isKing && abs(rec.To.Col-rec.From.Col) == 2 {
		if rec.To.Col == 6 { // Enroque corto: f -> h
			b.Squares[rec.From.Row][7] = b.Squares[rec.From.Row][5]
			b.Squares[rec.From.Row][5] = nil
		} else if rec.To.Col == 2 { // Enroque largo: d -> a
			b.Squares[rec.From.Row][0] = b.Squares[rec.From.Row][3]
			b.Squares[rec.From.Row][3] = nil
		}
	}

	// 4. Restaurar turno y metadatos exactos previos a la jugada
	b.Turn = rec.Piece.Color()
	b.Castling = rec.prevCastling
	b.EnPassantTarget = rec.prevEnPassantTarget
	b.HasEnPassant = rec.prevHasEnPassant
	b.HalfMoveClock = rec.prevHalfMoveClock
	b.FullMoveNumber = rec.prevFullMoveNumber
	b.Status = rec.prevStatus

	return nil
}

type Rook struct{ basePiece }

func (r *Rook) GetCandidateMoves(pos Position, b *Board) []Position {
	dirs := [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}}
	return b.slidingMoves(pos, r.color, dirs)
}

type Bishop struct{ basePiece }

func (bi *Bishop) GetCandidateMoves(pos Position, b *Board) []Position {
	dirs := [][2]int{{-1, -1}, {-1, 1}, {1, -1}, {1, 1}}
	return b.slidingMoves(pos, bi.color, dirs)
}

type Queen struct{ basePiece }

func (q *Queen) GetCandidateMoves(pos Position, b *Board) []Position {
	dirs := [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}, {-1, -1}, {-1, 1}, {1, -1}, {1, 1}}
	return b.slidingMoves(pos, q.color, dirs)
}

type King struct{ basePiece }

func (k *King) GetCandidateMoves(pos Position, b *Board) []Position {
	offsets := [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}, {-1, -1}, {-1, 1}, {1, -1}, {1, 1}}
	moves := b.steppingMoves(pos, k.color, offsets)

	opp := opponent(k.color)
	row := 0
	canKingSide, canQueenSide := b.Castling.WhiteKingSide, b.Castling.WhiteQueenSide
	if k.color == Black {
		row = 7
		canKingSide, canQueenSide = b.Castling.BlackKingSide, b.Castling.BlackQueenSide
	}

	if pos == (Position{Row: row, Col: 4}) && !b.IsSquareAttacked(pos, opp) {
		if canKingSide &&
			b.Squares[row][5] == nil && b.Squares[row][6] == nil &&
			!b.IsSquareAttacked(Position{Row: row, Col: 5}, opp) {
			if r, ok := b.Squares[row][7].(*Rook); ok && r.Color() == k.color {
				moves = append(moves, Position{Row: row, Col: 6})
			}
		}
		if canQueenSide &&
			b.Squares[row][1] == nil && b.Squares[row][2] == nil && b.Squares[row][3] == nil &&
			!b.IsSquareAttacked(Position{Row: row, Col: 3}, opp) {
			if r, ok := b.Squares[row][0].(*Rook); ok && r.Color() == k.color {
				moves = append(moves, Position{Row: row, Col: 2})
			}
		}
	}

	return moves
}

type Knight struct{ basePiece }

func (n *Knight) GetCandidateMoves(pos Position, b *Board) []Position {
	offsets := [][2]int{{-2, -1}, {-2, 1}, {-1, -2}, {-1, 2}, {1, -2}, {1, 2}, {2, -1}, {2, 1}}
	return b.steppingMoves(pos, n.color, offsets)
}

type Pawn struct{ basePiece }

func (p *Pawn) GetCandidateMoves(pos Position, b *Board) []Position {
	var moves []Position
	dir := 1
	startRow := 1
	if p.color == Black {
		dir = -1
		startRow = 6
	}

	next := Position{Row: pos.Row + dir, Col: pos.Col}
	if next.InBounds() && b.Squares[next.Row][next.Col] == nil {
		moves = append(moves, next)
		if pos.Row == startRow {
			next2 := Position{Row: pos.Row + 2*dir, Col: pos.Col}
			if next2.InBounds() && b.Squares[next2.Row][next2.Col] == nil {
				moves = append(moves, next2)
			}
		}
	}

	for _, dc := range []int{-1, 1} {
		diag := Position{Row: pos.Row + dir, Col: pos.Col + dc}
		if !diag.InBounds() {
			continue
		}
		target := b.Squares[diag.Row][diag.Col]
		if target != nil && target.Color() != p.color {
			moves = append(moves, diag)
		} else if b.HasEnPassant && diag == b.EnPassantTarget {
			moves = append(moves, diag)
		}
	}
	return moves
}

func opponent(c Color) Color {
	if c == White {
		return Black
	}
	return White
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (b *Board) IsSquareAttacked(sq Position, byColor Color) bool {
	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			p := b.Squares[r][c]
			if p == nil || p.Color() != byColor {
				continue
			}
			from := Position{Row: r, Col: c}

			switch p.(type) {
			case *Pawn:
				dir := 1
				if byColor == Black {
					dir = -1
				}
				if from.Row+dir == sq.Row && abs(from.Col-sq.Col) == 1 {
					return true
				}
			case *King:
				if abs(from.Row-sq.Row) <= 1 && abs(from.Col-sq.Col) <= 1 {
					return true
				}
			default:
				for _, target := range p.GetCandidateMoves(from, b) {
					if target == sq {
						return true
					}
				}
			}
		}
	}
	return false
}

func (b *Board) IsInCheck(color Color) bool {
	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			p := b.Squares[r][c]
			if _, ok := p.(*King); ok && p.Color() == color {
				return b.IsSquareAttacked(Position{Row: r, Col: c}, opponent(color))
			}
		}
	}
	return false
}

func (b *Board) wouldLeaveInCheck(from, to Position, color Color) bool {
	sim := *b
	sim.applyRawMove(from, to, nil)
	return sim.IsInCheck(color)
}

func (b *Board) HasAnyLegalMove(color Color) bool {
	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			from := Position{Row: r, Col: c}
			p := b.Squares[r][c]
			if p != nil && p.Color() == color {
				for _, to := range p.GetCandidateMoves(from, b) {
					if !b.wouldLeaveInCheck(from, to, color) {
						return true
					}
				}
			}
		}
	}
	return false
}

func NewRook(c Color) *Rook     { return &Rook{basePiece{color: c}} }
func NewKnight(c Color) *Knight { return &Knight{basePiece{color: c}} }
func NewBishop(c Color) *Bishop { return &Bishop{basePiece{color: c}} }
func NewQueen(c Color) *Queen   { return &Queen{basePiece{color: c}} }
func NewKing(c Color) *King     { return &King{basePiece{color: c}} }
func NewPawn(c Color) *Pawn     { return &Pawn{basePiece{color: c}} }

func NewBoard() *Board {
	b := &Board{
		Turn:           White,
		Status:         StatusActive,
		FullMoveNumber: 1,
		Castling: CastlingRights{
			WhiteKingSide:  true,
			WhiteQueenSide: true,
			BlackKingSide:  true,
			BlackQueenSide: true,
		},
	}

	setupBackRank := func(row int, c Color) {
		b.Squares[row] = [8]Piece{
			NewRook(c), NewKnight(c), NewBishop(c), NewQueen(c),
			NewKing(c), NewBishop(c), NewKnight(c), NewRook(c),
		}
	}

	setupBackRank(0, White)
	setupBackRank(7, Black)

	for col := 0; col < 8; col++ {
		b.Squares[1][col] = NewPawn(White)
		b.Squares[6][col] = NewPawn(Black)
	}

	b.positionHistory = []string{b.positionKey()}
	return b
}

// --- NOTACIÓN ALGEBRAICA (SAN) ---

func pieceLetter(p Piece) string {
	switch p.(type) {
	case *King:
		return "K"
	case *Queen:
		return "Q"
	case *Rook:
		return "R"
	case *Bishop:
		return "B"
	case *Knight:
		return "N"
	default:
		return ""
	}
}

func posToAlgebraic(p Position) string {
	return string([]byte{byte('a' + p.Col), byte('1' + p.Row)})
}

func parseAlgebraicSquare(s string) (Position, bool) {
	if len(s) != 2 {
		return Position{}, false
	}
	col := int(s[0] - 'a')
	row := int(s[1] - '1')
	pos := Position{Row: row, Col: col}
	return pos, pos.InBounds()
}

func (b *Board) formatSANBeforeMove(from, to Position, piece Piece, isCapture bool, promo Piece) string {
	if _, isKing := piece.(*King); isKing && abs(to.Col-from.Col) == 2 {
		if to.Col == 6 {
			return "O-O"
		}
		return "O-O-O"
	}

	if _, isPawn := piece.(*Pawn); isPawn {
		var sb strings.Builder
		if isCapture {
			sb.WriteByte(byte('a' + from.Col))
			sb.WriteByte('x')
		}
		sb.WriteString(posToAlgebraic(to))
		if promo != nil {
			sb.WriteByte('=')
			sb.WriteString(pieceLetter(promo))
		}
		return sb.String()
	}

	letter := pieceLetter(piece)
	ambiguous := false
	sameFile := false
	sameRank := false

	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			otherPos := Position{Row: r, Col: c}
			if otherPos == from {
				continue
			}
			other := b.Squares[r][c]
			if other == nil || other.Color() != piece.Color() || pieceLetter(other) != letter {
				continue
			}
			for _, cand := range other.GetCandidateMoves(otherPos, b) {
				if cand == to && !b.wouldLeaveInCheck(otherPos, to, piece.Color()) {
					ambiguous = true
					if otherPos.Col == from.Col {
						sameFile = true
					}
					if otherPos.Row == from.Row {
						sameRank = true
					}
				}
			}
		}
	}

	var sb strings.Builder
	sb.WriteString(letter)
	if ambiguous {
		if !sameFile {
			sb.WriteByte(byte('a' + from.Col))
		} else if !sameRank {
			sb.WriteByte(byte('1' + from.Row))
		} else {
			sb.WriteString(posToAlgebraic(from))
		}
	}
	if isCapture {
		sb.WriteByte('x')
	}
	sb.WriteString(posToAlgebraic(to))
	return sb.String()
}

func (b *Board) PlaySAN(san string) error {
	if b.isGameOver() {
		return ErrGameOver
	}

	clean := strings.TrimSpace(san)
	clean = strings.ReplaceAll(clean, "0-0-0", "O-O-O")
	clean = strings.ReplaceAll(clean, "0-0", "O-O")

	expectMate := strings.HasSuffix(clean, "#")
	expectCheck := strings.HasSuffix(clean, "+")
	clean = strings.TrimRight(clean, "+#?!")

	type candidate struct {
		from  Position
		to    Position
		promo Piece
	}
	var matches []candidate

	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			from := Position{Row: r, Col: c}
			piece := b.Squares[r][c]
			if piece == nil || piece.Color() != b.Turn {
				continue
			}

			_, isPawn := piece.(*Pawn)
			for _, to := range piece.GetCandidateMoves(from, b) {
				if b.wouldLeaveInCheck(from, to, b.Turn) {
					continue
				}

				isCapture := b.Squares[to.Row][to.Col] != nil || (isPawn && b.HasEnPassant && to == b.EnPassantTarget)
				isPromo := isPawn && (to.Row == 7 || to.Row == 0)

				if isPromo {
					promos := []Piece{
						NewQueen(b.Turn),
						NewRook(b.Turn),
						NewBishop(b.Turn),
						NewKnight(b.Turn),
					}
					for _, pr := range promos {
						if b.formatSANBeforeMove(from, to, piece, isCapture, pr) == clean {
							matches = append(matches, candidate{from: from, to: to, promo: pr})
						}
					}
				} else {
					if b.formatSANBeforeMove(from, to, piece, isCapture, nil) == clean {
						matches = append(matches, candidate{from: from, to: to, promo: nil})
					}
				}
			}
		}
	}

	if len(matches) != 1 {
		return ErrInvalidMove
	}

	m := matches[0]

	if expectMate || expectCheck {
		sim := *b
		movedPiece := sim.Squares[m.from.Row][m.from.Col]
		_, isPawn := movedPiece.(*Pawn)
		sim.applyRawMove(m.from, m.to, m.promo)
		sim.updateCastlingRights(m.from, m.to, movedPiece)
		sim.updateEnPassantState(m.from, m.to, isPawn)
		sim.Turn = opponent(sim.Turn)
		sim.UpdateState()
		if expectMate && sim.Status != StatusCheckmate {
			return ErrInvalidMove
		}
		if expectCheck && sim.Status != StatusCheck && sim.Status != StatusCheckmate {
			return ErrInvalidMove
		}
	}

	return b.MovePromote(m.from, m.to, m.promo)
}

func (b *Board) SANHistory() []string {
	out := make([]string, len(b.History))
	for i, rec := range b.History {
		out[i] = rec.SAN
	}
	return out
}

// --- SERIALIZACIÓN FEN (ToFEN / LoadFEN) ---

func fenCharForPiece(p Piece) byte {
	var ch byte
	switch p.(type) {
	case *Pawn:
		ch = 'P'
	case *Knight:
		ch = 'N'
	case *Bishop:
		ch = 'B'
	case *Rook:
		ch = 'R'
	case *Queen:
		ch = 'Q'
	case *King:
		ch = 'K'
	}
	if p.Color() == Black {
		ch += 'a' - 'A'
	}
	return ch
}

// positionKey genera los primeros 4 campos del FEN (usado para ToFEN y triple repetición)
func (b *Board) positionKey() string {
	var sb strings.Builder

	// 1. Posición de piezas desde fila 7 (rango 8) hasta fila 0 (rango 1)
	for r := 7; r >= 0; r-- {
		empty := 0
		for c := 0; c < 8; c++ {
			p := b.Squares[r][c]
			if p == nil {
				empty++
			} else {
				if empty > 0 {
					sb.WriteByte(byte('0' + empty))
					empty = 0
				}
				sb.WriteByte(fenCharForPiece(p))
			}
		}
		if empty > 0 {
			sb.WriteByte(byte('0' + empty))
		}
		if r > 0 {
			sb.WriteByte('/')
		}
	}

	// 2. Turno activo
	if b.Turn == Black {
		sb.WriteString(" b ")
	} else {
		sb.WriteString(" w ")
	}

	// 3. Derechos de enroque
	var castling strings.Builder
	if b.Castling.WhiteKingSide {
		castling.WriteByte('K')
	}
	if b.Castling.WhiteQueenSide {
		castling.WriteByte('Q')
	}
	if b.Castling.BlackKingSide {
		castling.WriteByte('k')
	}
	if b.Castling.BlackQueenSide {
		castling.WriteByte('q')
	}
	if castling.Len() == 0 {
		sb.WriteByte('-')
	} else {
		sb.WriteString(castling.String())
	}
	sb.WriteByte(' ')

	// 4. Casilla de captura al paso
	if b.HasEnPassant {
		sb.WriteString(posToAlgebraic(b.EnPassantTarget))
	} else {
		sb.WriteByte('-')
	}

	return sb.String()
}

func (b *Board) ToFEN() string {
	fullMove := b.FullMoveNumber
	if fullMove <= 0 {
		fullMove = 1
	}
	return fmt.Sprintf("%s %d %d", b.positionKey(), b.HalfMoveClock, fullMove)
}

func LoadFEN(fen string) (*Board, error) {
	fields := strings.Fields(fen)
	if len(fields) != 6 {
		return nil, ErrInvalidFEN
	}

	b := &Board{}

	// 1. Tablero (8 filas separadas por '/')
	ranks := strings.Split(fields[0], "/")
	if len(ranks) != 8 {
		return nil, ErrInvalidFEN
	}
	for i, rankStr := range ranks {
		row := 7 - i
		col := 0
		for j := 0; j < len(rankStr); j++ {
			ch := rankStr[j]
			if ch >= '1' && ch <= '8' {
				col += int(ch - '0')
				continue
			}
			if col >= 8 {
				return nil, ErrInvalidFEN
			}
			color := White
			if ch >= 'a' && ch <= 'z' {
				color = Black
				ch -= 'a' - 'A'
			}
			switch ch {
			case 'P':
				b.Squares[row][col] = NewPawn(color)
			case 'N':
				b.Squares[row][col] = NewKnight(color)
			case 'B':
				b.Squares[row][col] = NewBishop(color)
			case 'R':
				b.Squares[row][col] = NewRook(color)
			case 'Q':
				b.Squares[row][col] = NewQueen(color)
			case 'K':
				b.Squares[row][col] = NewKing(color)
			default:
				return nil, ErrInvalidFEN
			}
			col++
		}
		if col != 8 {
			return nil, ErrInvalidFEN
		}
	}

	// 2. Turno
	switch fields[1] {
	case "w":
		b.Turn = White
	case "b":
		b.Turn = Black
	default:
		return nil, ErrInvalidFEN
	}

	// 3. Derechos de enroque
	if fields[2] != "-" {
		for i := 0; i < len(fields[2]); i++ {
			switch fields[2][i] {
			case 'K':
				b.Castling.WhiteKingSide = true
			case 'Q':
				b.Castling.WhiteQueenSide = true
			case 'k':
				b.Castling.BlackKingSide = true
			case 'q':
				b.Castling.BlackQueenSide = true
			default:
				return nil, ErrInvalidFEN
			}
		}
	}

	// 4. Casilla al paso
	if fields[3] != "-" {
		ep, ok := parseAlgebraicSquare(fields[3])
		if !ok || (ep.Row != 2 && ep.Row != 5) {
			return nil, ErrInvalidFEN
		}
		b.EnPassantTarget = ep
		b.HasEnPassant = true
	}

	// 5 y 6. Contadores de jugadas
	halfMove, err := strconv.Atoi(fields[4])
	if err != nil || halfMove < 0 {
		return nil, ErrInvalidFEN
	}
	fullMove, err := strconv.Atoi(fields[5])
	if err != nil || fullMove < 1 {
		return nil, ErrInvalidFEN
	}
	b.HalfMoveClock = halfMove
	b.FullMoveNumber = fullMove

	b.positionHistory = []string{b.positionKey()}
	b.UpdateState()
	return b, nil
}

// --- EXPORTADOR E IMPORTADOR PGN ---

func (b *Board) resultToken() string {
	switch b.Status {
	case StatusCheckmate:
		// b.Turn es quien quedó en jaque mate -> ganó el oponente
		if b.Turn == White {
			return "0-1"
		}
		return "1-0"
	case StatusStalemate, StatusDraw:
		return "1/2-1/2"
	default:
		return "*"
	}
}

func (b *Board) ExportPGN() string {
	var parts []string
	for i, rec := range b.History {
		if i%2 == 0 {
			parts = append(parts, fmt.Sprintf("%d. %s", (i/2)+1, rec.SAN))
		} else {
			parts = append(parts, rec.SAN)
		}
	}
	parts = append(parts, b.resultToken())
	return strings.Join(parts, " ")
}

func LoadPGN(pgn string) (*Board, error) {
	// 1. Limpiar cabeceras [Tag "..."], comentarios {...}, comentarios ';' y variantes (...)
	var cleaned strings.Builder
	inBrace := false
	inBracket := false
	parenDepth := 0

	lines := strings.Split(pgn, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inBrace && strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			continue
		}
		for i := 0; i < len(line); i++ {
			ch := line[i]
			if !inBrace && !inBracket && parenDepth == 0 && ch == ';' {
				break // Comentario hasta fin de línea
			}
			switch ch {
			case '{':
				if !inBracket {
					inBrace = true
				}
			case '}':
				inBrace = false
			case '[':
				if !inBrace {
					inBracket = true
				}
			case ']':
				inBracket = false
			case '(':
				if !inBrace && !inBracket {
					parenDepth++
				}
			case ')':
				if !inBrace && !inBracket && parenDepth > 0 {
					parenDepth--
				}
			default:
				if !inBrace && !inBracket && parenDepth == 0 {
					cleaned.WriteByte(ch)
				}
			}
		}
		cleaned.WriteByte(' ')
	}

	tokens := strings.Fields(cleaned.String())
	if len(tokens) == 0 {
		return nil, ErrInvalidPGN
	}

	b := NewBoard()
	playedAny := false

	for _, tok := range tokens {
		// Ignorar resultados finales PGN
		if tok == "1-0" || tok == "0-1" || tok == "1/2-1/2" || tok == "*" {
			break
		}
		// Ignorar NAGs numéricos (ej. $1, $2)
		if strings.HasPrefix(tok, "$") {
			continue
		}
		// Separar número de jugada pegado (ej. "1.e4" o "12...Nf6") o suelto ("1.")
		if dotIdx := strings.LastIndexByte(tok, '.'); dotIdx != -1 {
			tok = tok[dotIdx+1:]
			if tok == "" {
				continue
			}
		}

		if err := b.PlaySAN(tok); err != nil {
			return nil, fmt.Errorf("%w: %s (%v)", ErrInvalidPGN, tok, err)
		}
		playedAny = true
	}

	if !playedAny {
		return nil, ErrInvalidPGN
	}
	return b, nil
}
