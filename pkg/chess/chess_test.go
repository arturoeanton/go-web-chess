package chess

import (
	"slices"
	"testing"
)

// --- 1. ENROQUE (CASTLING) ---

func TestWhiteKingsideCastling(t *testing.T) {
	b := NewBoard()
	// Despejamos f1 y g1 para habilitar el enroque corto blanco
	b.Squares[0][5] = nil
	b.Squares[0][6] = nil

	// Rey mueve 2 casillas: e1 (0,4) -> g1 (0,6)
	if err := b.Move(Position{0, 4}, Position{0, 6}); err != nil {
		t.Fatalf("expected valid kingside castling, got %v", err)
	}

	// El Rey debe estar en g1 y la Torre debe haber saltado de h1 (0,7) a f1 (0,5)
	if _, ok := b.Squares[0][6].(*King); !ok {
		t.Errorf("expected King at g1 (0,6)")
	}
	if _, ok := b.Squares[0][5].(*Rook); !ok {
		t.Errorf("expected Rook at f1 (0,5)")
	}
	if b.Squares[0][7] != nil {
		t.Errorf("expected h1 (0,7) to be empty after castling")
	}
}

func TestCannotCastleThroughAttackedSquare(t *testing.T) {
	b := NewBoard()
	b.Squares[0][5] = nil            // f1 libre
	b.Squares[0][6] = nil            // g1 libre
	b.Squares[1][5] = nil            // Quitamos peón blanco de f2
	b.Squares[6][5] = nil            // Quitamos peón negro de f7 que tapaba a su torre
	b.Squares[7][5] = NewRook(Black) // Torre negra en f8 ataca f1 (0,5)

	if err := b.Move(Position{0, 4}, Position{0, 6}); err != ErrInvalidMove {
		t.Errorf("expected ErrInvalidMove when castling through check, got %v", err)
	}
}

func TestCannotCastleAfterRookMoved(t *testing.T) {
	b := NewBoard()
	b.Squares[0][5] = nil
	b.Squares[0][6] = nil

	// Torre blanca se mueve h1 -> g1, negras juegan algo, Torre vuelve g1 -> h1
	_ = b.Move(Position{0, 7}, Position{0, 6})
	_ = b.Move(Position{6, 0}, Position{5, 0})
	_ = b.Move(Position{0, 6}, Position{0, 7})
	_ = b.Move(Position{5, 0}, Position{4, 0})

	// Aunque Rey y Torre están en sus casillas originales, la Torre ya se movió
	if err := b.Move(Position{0, 4}, Position{0, 6}); err != ErrInvalidMove {
		t.Errorf("expected ErrInvalidMove after rook moved, got %v", err)
	}
}

// --- 2. CAPTURA AL PASO (EN PASSANT) ---

func TestEnPassantCapture(t *testing.T) {
	b := NewBoard()
	// Colocamos un peón blanco avanzado en e5 (Row 4, Col 4)
	b.Squares[4][4] = NewPawn(White)
	b.Squares[1][4] = nil
	b.Turn = Black

	// Negras juegan d7 -> d5 (salto doble al lado del peón blanco)
	if err := b.Move(Position{6, 3}, Position{4, 3}); err != nil {
		t.Fatalf("setup double pawn push failed: %v", err)
	}

	// Blancas capturan al paso: e5 (4,4) -> d6 (5,3)
	if err := b.Move(Position{4, 4}, Position{5, 3}); err != nil {
		t.Fatalf("expected valid en passant capture, got %v", err)
	}

	// El peón blanco queda en d6 (5,3) y el peón negro de d5 (4,3) desaparece
	if _, ok := b.Squares[5][3].(*Pawn); !ok {
		t.Errorf("expected White Pawn at d6 (5,3)")
	}
	if b.Squares[4][3] != nil {
		t.Errorf("expected captured Black Pawn at d5 (4,3) to be removed")
	}
}

func TestEnPassantExpiresAfterOneTurn(t *testing.T) {
	b := NewBoard()
	b.Squares[4][4] = NewPawn(White)
	b.Squares[1][4] = nil
	b.Turn = Black

	// 1... d7 -> d5
	_ = b.Move(Position{6, 3}, Position{4, 3})
	// 2. Blancas juegan otra cosa (a2 -> a3)
	_ = b.Move(Position{1, 0}, Position{2, 0})
	// 2... Negras juegan otra cosa (a7 -> a6)
	_ = b.Move(Position{6, 0}, Position{5, 0})

	// 3. Blancas intentan capturar al paso tarde: debe fallar
	if err := b.Move(Position{4, 4}, Position{5, 3}); err != ErrInvalidMove {
		t.Errorf("expected ErrInvalidMove for expired en passant, got %v", err)
	}
}

// --- 3. SUB-CORONACIÓN (UNDERPROMOTION) ---

func TestUnderpromotionToKnightWithCheck(t *testing.T) {
	b := &Board{Turn: White, Status: StatusActive}
	b.Squares[0][0] = NewKing(White)
	b.Squares[1][0] = NewPawn(White) // Peón extra en a2 para que no sea tablas automáticas K+N vs K
	b.Squares[6][4] = NewPawn(White) // Peón blanco en e7 -> corona en e8 (7,4)
	b.Squares[5][5] = NewKing(Black) // Rey negro en f6 (5,5)

	if err := b.MovePromote(Position{6, 4}, Position{7, 4}, NewKnight(White)); err != nil {
		t.Fatalf("expected valid knight promotion, got %v", err)
	}

	if _, ok := b.Squares[7][4].(*Knight); !ok {
		t.Errorf("expected Knight at e8 (7,4), got %T", b.Squares[7][4])
	}
	if b.Status != StatusCheck {
		t.Errorf("expected StatusCheck from promoted Knight, got %s", b.Status)
	}
}

func TestAlgebraicNotationAndHistory_FoolsMate(t *testing.T) {
	b := NewBoard()

	moves := []string{"f3", "e5", "g4", "Qh4#"}
	for _, san := range moves {
		if err := b.PlaySAN(san); err != nil {
			t.Fatalf("failed to play SAN move %q: %v", san, err)
		}
	}

	if b.Status != StatusCheckmate {
		t.Errorf("expected StatusCheckmate, got %s", b.Status)
	}

	// Verificar que el historial guardó las jugadas en notación algebraica oficial
	wantHistory := []string{"f3", "e5", "g4", "Qh4#"}
	gotHistory := b.SANHistory()
	if len(gotHistory) != len(wantHistory) {
		t.Fatalf("expected %d moves in history, got %d (%v)", len(wantHistory), len(gotHistory), gotHistory)
	}
	for i := range wantHistory {
		if gotHistory[i] != wantHistory[i] {
			t.Errorf("history[%d]: expected %q, got %q", i, wantHistory[i], gotHistory[i])
		}
	}
}

func TestAlgebraicDisambiguationAndSpecialMoves(t *testing.T) {
	b := NewBoard()

	// Apertura Italiana con enroque y capturas: 1. e4 e5 2. Nf3 Nc6 3. Bc4 Nf6 4. O-O Nxe4
	seq := []string{"e4", "e5", "Nf3", "Nc6", "Bc4", "Nf6", "O-O", "Nxe4"}
	for _, san := range seq {
		if err := b.PlaySAN(san); err != nil {
			t.Fatalf("failed on move %q: %v", san, err)
		}
	}

	// Probar que incluso si jugás por coordenadas con Move(), el historial registra SAN ("Re1")
	// Torre blanca de f1 (0,5) a e1 (0,4)
	if err := b.Move(Position{0, 5}, Position{0, 4}); err != nil {
		t.Fatalf("failed rook move f1->e1: %v", err)
	}

	got := b.SANHistory()
	lastMove := got[len(got)-1]
	if lastMove != "Re1" {
		t.Errorf("expected Move() to auto-record SAN %q, got %q", "Re1", lastMove)
	}
}

func TestAlgebraicAmbiguousKnights(t *testing.T) {
	b := &Board{Turn: White, Status: StatusActive}
	b.Squares[0][0] = NewKing(White)
	b.Squares[7][7] = NewKing(Black)
	// Dos caballos blancos (en b1 y f3) que ambos pueden saltar a d2 (Row 1, Col 3)
	b.Squares[0][1] = NewKnight(White) // b1
	b.Squares[2][5] = NewKnight(White) // f3

	// "Nd2" a secas es ambiguo -> debe fallar
	if err := b.PlaySAN("Nd2"); err != ErrInvalidMove {
		t.Errorf("expected ErrInvalidMove on ambiguous SAN 'Nd2', got %v", err)
	}

	// "Nbd2" desambigua por columna 'b' -> debe pasar y quedar registrado como "Nbd2"
	if err := b.PlaySAN("Nbd2"); err != nil {
		t.Fatalf("expected valid disambiguated move 'Nbd2', got %v", err)
	}
	if got := b.SANHistory(); got[0] != "Nbd2" {
		t.Errorf("expected recorded SAN 'Nbd2', got %q", got[0])
	}
}

// --- 4. TABLAS FIDE (MATERIAL INSUFICIENTE, 50 MOVIMIENTOS, TRIPLE REPETICIÓN) ---

func TestDrawByInsufficientMaterial(t *testing.T) {
	b := &Board{Turn: White, Status: StatusActive}
	b.Squares[0][0] = NewKing(White)
	b.Squares[0][1] = NewKnight(White)
	b.Squares[7][7] = NewKing(Black)
	b.Squares[2][2] = NewPawn(Black)

	if err := b.Move(Position{0, 1}, Position{2, 2}); err != nil {
		t.Fatalf("expected valid capture, got %v", err)
	}

	if b.Status != StatusDraw {
		t.Errorf("expected StatusDraw by insufficient material (K+N vs K), got %s", b.Status)
	}
}

func TestDrawByFiftyMoveRule(t *testing.T) {
	// Cargamos una posición con 99 medios-movimientos (49.5 jugadas) sin capturas ni peones
	b, err := LoadFEN("8/8/4k3/8/8/4K3/4R3/8 w - - 99 50")
	if err != nil {
		t.Fatalf("LoadFEN failed: %v", err)
	}

	// Jugada 100 sin captura ni movimiento de peón -> dispara regla de los 50 movimientos
	if err := b.PlaySAN("Rf2"); err != nil {
		t.Fatalf("PlaySAN failed: %v", err)
	}

	if b.Status != StatusDraw {
		t.Errorf("expected StatusDraw by 50-move rule, got %s", b.Status)
	}
}

func TestDrawByThreefoldRepetition(t *testing.T) {
	b := NewBoard() // Posición inicial = ocurrencia #1

	seq := []string{
		"Nf3", "Nf6", "Ng1", "Ng8", // Vuelve a pos inicial (#2)
		"Nf3", "Nf6", "Ng1", "Ng8", // Vuelve a pos inicial (#3)
	}
	for i, san := range seq {
		if err := b.PlaySAN(san); err != nil {
			t.Fatalf("move %d (%s) failed: %v", i, san, err)
		}
	}

	if b.Status != StatusDraw {
		t.Errorf("expected StatusDraw by threefold repetition, got %s", b.Status)
	}
}

// --- 5. SERIALIZACIÓN FEN (ToFEN / LoadFEN) ---

func TestInitialBoardToFEN(t *testing.T) {
	b := NewBoard()
	want := "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"
	if got := b.ToFEN(); got != want {
		t.Errorf("initial FEN mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestFENAfterMovesAndLoadFENRoundtrip(t *testing.T) {
	b := NewBoard()
	// 1. e4 c5 2. Nf3 (estándar Siciliana)
	_ = b.PlaySAN("e4")
	_ = b.PlaySAN("c5")
	_ = b.PlaySAN("Nf3")

	want := "rnbqkbnr/pp1ppppp/8/2p5/4P3/5N2/PPPP1PPP/RNBQKB1R b KQkq - 1 2"
	got := b.ToFEN()
	if got != want {
		t.Fatalf("FEN mismatch after 1.e4 c5 2.Nf3:\ngot:  %q\nwant: %q", got, want)
	}

	// Roundtrip: cargar ese FEN en un tablero nuevo y verificar que ToFEN sea idéntico
	loaded, err := LoadFEN(got)
	if err != nil {
		t.Fatalf("LoadFEN failed: %v", err)
	}
	if loaded.ToFEN() != want {
		t.Errorf("roundtrip FEN mismatch:\ngot:  %q\nwant: %q", loaded.ToFEN(), want)
	}
}

// --- 6. EXPORTADOR E IMPORTADOR PGN ---

func TestExportAndImportPGN(t *testing.T) {
	b := NewBoard()
	for _, m := range []string{"f3", "e5", "g4", "Qh4#"} {
		_ = b.PlaySAN(m)
	}

	pgn := b.ExportPGN()
	want := "1. f3 e5 2. g4 Qh4# 0-1"
	if pgn != want {
		t.Errorf("ExportPGN mismatch:\ngot:  %q\nwant: %q", pgn, want)
	}

	// Importar un PGN completo (con tags y comentarios) en un tablero limpio
	rawPGN := `
[Event "Casual Game"]
[Site "Buenos Aires"]

1. e4 {Apertura de rey} e5 2. Nf3 Nc6 3. Bb5 a6 *
`
	imported, err := LoadPGN(rawPGN)
	if err != nil {
		t.Fatalf("LoadPGN failed: %v", err)
	}
	if len(imported.History) != 6 {
		t.Fatalf("expected 6 half-moves imported, got %d", len(imported.History))
	}
	if imported.SANHistory()[4] != "Bb5" {
		t.Errorf("expected 5th ply to be 'Bb5', got %q", imported.SANHistory()[4])
	}
}

// --- 7. LEGAL MOVES (PARA UI WEB) ---

func TestLegalMovesFiltersPinsAndWrongTurn(t *testing.T) {
	b := &Board{Turn: White, Status: StatusActive}
	b.Squares[0][4] = NewKing(White) // Rey blanco en e1 (0,4)
	b.Squares[1][4] = NewRook(White) // Torre blanca clavada en e2 (1,4)
	b.Squares[7][4] = NewRook(Black) // Torre negra atacando por columna 'e' en e8 (7,4)

	// 1. Consultar casilla vacía o pieza del rival fuera de turno -> vacío
	if moves := b.LegalMoves(Position{4, 4}); len(moves) != 0 {
		t.Errorf("expected 0 moves for empty square, got %d", len(moves))
	}
	if moves := b.LegalMoves(Position{7, 4}); len(moves) != 0 {
		t.Errorf("expected 0 moves for opponent piece out of turn, got %d", len(moves))
	}

	// 2. La Torre blanca en e2 está clavada verticalmente:
	// tiene 14 candidatos geométricos, pero solo 6 jugadas legales (mantenerse en Col 4: e3..e8)
	moves := b.LegalMoves(Position{1, 4})
	if len(moves) != 6 {
		t.Fatalf("expected exactly 6 legal moves along pinned file, got %d (%v)", len(moves), moves)
	}
	for _, m := range moves {
		if m.Col != 4 {
			t.Errorf("pinned rook leaked illegal horizontal move to %v", m)
		}
	}
}

// --- 8. UNDO MOVE (DESHACER JUGADAS ESPECIALES Y MATE) ---

func TestUndoMoveRestoresFENOnCastlingAndEnPassant(t *testing.T) {
	b := NewBoard()

	if err := b.UndoMove(); err != ErrNoMoveToUndo {
		t.Fatalf("expected ErrNoMoveToUndo on fresh board, got %v", err)
	}

	setupMoves := []string{"e4", "a6", "e5", "d5"} // d5 habilita exd6 al paso
	for _, m := range setupMoves {
		_ = b.PlaySAN(m)
	}

	fenBeforeEP := b.ToFEN()

	if err := b.PlaySAN("exd6"); err != nil {
		t.Fatalf("exd6 failed: %v", err)
	}
	if err := b.UndoMove(); err != nil {
		t.Fatalf("UndoMove after en passant failed: %v", err)
	}

	if got := b.ToFEN(); got != fenBeforeEP {
		t.Errorf("FEN mismatch after undoing en passant:\ngot:  %q\nwant: %q", got, fenBeforeEP)
	}

	_ = b.PlaySAN("Nf3")
	_ = b.PlaySAN("Nc6")
	_ = b.PlaySAN("Be2")
	_ = b.PlaySAN("Nf6")
	fenBeforeCastle := b.ToFEN()

	if err := b.PlaySAN("O-O"); err != nil {
		t.Fatalf("O-O failed: %v", err)
	}
	if err := b.UndoMove(); err != nil {
		t.Fatalf("UndoMove after castling failed: %v", err)
	}
	if got := b.ToFEN(); got != fenBeforeCastle {
		t.Errorf("FEN mismatch after undoing castling:\ngot:  %q\nwant: %q", got, fenBeforeCastle)
	}
}

func TestUndoMoveRevertsCheckmateAndAllowsReplay(t *testing.T) {
	b := NewBoard()
	for _, m := range []string{"f3", "e5", "g4", "Qh4#"} {
		_ = b.PlaySAN(m)
	}
	if b.Status != StatusCheckmate {
		t.Fatalf("expected checkmate, got %s", b.Status)
	}

	if err := b.UndoMove(); err != nil {
		t.Fatalf("UndoMove on checkmate failed: %v", err)
	}
	if b.Status != StatusActive {
		t.Errorf("expected StatusActive after undoing mate, got %s", b.Status)
	}
	if b.Turn != Black {
		t.Errorf("expected Black turn after undoing Qh4#, got %s", b.Turn)
	}
	if len(b.SANHistory()) != 3 {
		t.Errorf("expected 3 moves in history, got %d", len(b.SANHistory()))
	}

	if err := b.PlaySAN("d5"); err != nil {
		t.Errorf("expected Black to be able to play 'd5' after undo, got %v", err)
	}
}

// --- 9. REFACTOR DRY (steppingMoves) Y SEGURIDAD DE MEMORIA EN CLONE() ---

func TestSteppingMovesBoundsAndFriendlyFire(t *testing.T) {
	b := &Board{Turn: White, Status: StatusActive}
	b.Squares[0][0] = NewKing(White)   // Rey en esquina a1 (3 casillas vecinas: a2, b1, b2)
	b.Squares[0][1] = NewKnight(White) // Caballo aliado bloqueando b1 (deja solo a2 y b2 al Rey)
	b.Squares[7][7] = NewKing(Black)

	kingMoves := b.LegalMoves(Position{0, 0})
	if len(kingMoves) != 2 {
		t.Fatalf("expected 2 legal moves for corner King with 1 friendly neighbor, got %d (%v)", len(kingMoves), kingMoves)
	}

	// El caballo en b1 (0,1) tiene 3 saltos dentro del tablero: a3 (2,0), c3 (2,2) y d2 (1,3)
	knightMoves := b.LegalMoves(Position{0, 1})
	if len(knightMoves) != 3 {
		t.Fatalf("expected 3 legal moves for Knight at b1, got %d (%v)", len(knightMoves), knightMoves)
	}
}

func TestCloneIsolatesHistoryAndPreventsSliceAliasing(t *testing.T) {
	b := NewBoard()
	// Jugamos 5 medios-movimientos para que Go reserve capacidad extra (cap > len) en los slices
	for _, m := range []string{"e4", "e5", "Nf3", "Nc6", "Bb5"} {
		if err := b.PlaySAN(m); err != nil {
			t.Fatalf("setup move %s failed: %v", m, err)
		}
	}

	origFEN := b.ToFEN()
	origHistory := b.SANHistory()

	// Clonamos, deshacemos la última jugada ("Bb5") y jugamos otra rama ("Bc4") en el clon.
	// Si compartieran el backing array, este append pisaría "Bb5" por "Bc4" en el tablero original.
	clone := b.Clone()
	if err := clone.UndoMove(); err != nil {
		t.Fatalf("clone UndoMove failed: %v", err)
	}
	if err := clone.PlaySAN("Bc4"); err != nil {
		t.Fatalf("clone PlaySAN('Bc4') failed: %v", err)
	}

	if got := b.ToFEN(); got != origFEN {
		t.Errorf("original board FEN mutated by clone!\ngot:  %q\nwant: %q", got, origFEN)
	}
	if !slices.Equal(b.SANHistory(), origHistory) {
		t.Errorf("original History slice corrupted by clone aliasing!\ngot:  %v\nwant: %v", b.SANHistory(), origHistory)
	}
	if clone.SANHistory()[4] != "Bc4" {
		t.Errorf("expected clone branch to have 'Bc4', got %q", clone.SANHistory()[4])
	}
}

// --- 10. ADAPTADORES WEB / UCI (MoveUCI y AllLegalMovesUCI) ---

func TestMoveUCIAndUnderpromotion(t *testing.T) {
	b := NewBoard()

	// Apertura + enroque corto vía UCI ("e1g1")
	uciSeq := []string{"e2e4", "e7e5", "g1f3", "b8c6", "f1c4", "g8f6", "e1g1"}
	for _, uci := range uciSeq {
		if err := b.MoveUCI(uci); err != nil {
			t.Fatalf("MoveUCI(%q) failed: %v", uci, err)
		}
	}
	if got := b.SANHistory()[6]; got != "O-O" {
		t.Errorf("expected UCI 'e1g1' to record SAN 'O-O', got %q", got)
	}

	// Sub-coronación vía UCI ("e7e8n")
	promoBoard, err := LoadFEN("8/P3P3/5k2/8/8/8/8/K7 w - - 0 1")
	if err != nil {
		t.Fatalf("LoadFEN failed: %v", err)
	}
	if err := promoBoard.MoveUCI("e7e8n"); err != nil {
		t.Fatalf("MoveUCI('e7e8n') failed: %v", err)
	}
	if _, ok := promoBoard.Squares[7][4].(*Knight); !ok {
		t.Errorf("expected Knight at e8 after 'e7e8n', got %T", promoBoard.Squares[7][4])
	}
	if promoBoard.Status != StatusCheck {
		t.Errorf("expected StatusCheck after 'e7e8n', got %s", promoBoard.Status)
	}

	// Formato UCI inválido debe fallar limpio
	if err := b.MoveUCI("z9z9"); err != ErrInvalidMove {
		t.Errorf("expected ErrInvalidMove on malformed UCI, got %v", err)
	}
}

func TestAllLegalMovesUCIMapForFrontend(t *testing.T) {
	b := NewBoard()
	legalMap := b.AllLegalMovesUCI()

	// En la posición inicial, las blancas tienen 10 piezas con jugadas legales (8 peones + 2 caballos) = 20 jugadas totales
	if len(legalMap) != 10 {
		t.Fatalf("expected 10 movable pieces on initial board, got %d", len(legalMap))
	}

	totalMoves := 0
	for _, dests := range legalMap {
		totalMoves += len(dests)
	}
	if totalMoves != 20 {
		t.Errorf("expected 20 total initial legal moves, got %d", totalMoves)
	}

	if !slices.Contains(legalMap["e2"], "e4") || !slices.Contains(legalMap["g1"], "f3") {
		t.Errorf("expected e2->e4 and g1->f3 in AllLegalMovesUCI, got e2=%v, g1=%v", legalMap["e2"], legalMap["g1"])
	}
}
