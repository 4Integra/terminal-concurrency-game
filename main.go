package main

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	width        = 40
	height       = 18
	maxItems     = 6
	winScore     = 10
	startTimer   = 60
	initialLives = 3
)

type Position struct {
	X int
	Y int
}

type model struct {
	Player     Position
	Enemies    map[string]Position
	Items      []Position
	Score      int
	TimeLeft   int
	Lives      int
	Difficulty int
	Message    string
	GameOver   bool

	eventCh            <-chan tea.Msg
	cancel             context.CancelFunc
	randomDifficultyCh chan int
	patrolDifficultyCh chan int
	workersStopped     bool
}

type clockMsg struct{}

type spawnMsg struct {
	Pos Position
}

type enemyMoveMsg struct {
	EntityID string
	DX       int
	DY       int
}

type workersStoppedMsg struct{}

func main() {
	ctx, cancel := context.WithCancel(context.Background())

	eventCh := make(chan tea.Msg, 32)
	randomDifficultyCh := make(chan int, 1)
	patrolDifficultyCh := make(chan int, 1)

	var wg sync.WaitGroup

	wg.Add(1)
	go runClock(ctx, &wg, eventCh)

	wg.Add(1)
	go runItemSpawner(ctx, &wg, eventCh)

	wg.Add(1)
	go runRandomEnemy(ctx, &wg, eventCh, randomDifficultyCh)

	wg.Add(1)
	go runPatrolEnemy(ctx, &wg, eventCh, patrolDifficultyCh)

	doneCh := make(chan struct{})

	go func() {
		wg.Wait()
		close(eventCh)
		close(doneCh)
	}()

	p := tea.NewProgram(
		initialModel(cancel, eventCh, randomDifficultyCh, patrolDifficultyCh),
		tea.WithAltScreen(),
	)

	if _, err := p.Run(); err != nil {
		fmt.Println("Erro ao iniciar o jogo:", err)
	}

	cancel()
	<-doneCh

	fmt.Println("Jogo encerrado com segurança.")
}

func initialModel(
	cancel context.CancelFunc,
	eventCh <-chan tea.Msg,
	randomDifficultyCh chan int,
	patrolDifficultyCh chan int,
) model {
	return model{
		Player: Position{X: width / 2, Y: height / 2},
		Enemies: map[string]Position{
			"RANDOM": {X: 3, Y: 3},
			"PATROL": {X: width - 4, Y: height - 4},
		},
		Items: []Position{
			{X: 5, Y: 5},
			{X: width - 6, Y: 4},
		},
		Score:              0,
		TimeLeft:           startTimer,
		Lives:              initialLives,
		Difficulty:         1,
		Message:            "Colete 10 itens sem perder todas as vidas.",
		eventCh:            eventCh,
		cancel:             cancel,
		randomDifficultyCh: randomDifficultyCh,
		patrolDifficultyCh: patrolDifficultyCh,
	}
}

func (m model) Init() tea.Cmd {
	sendDifficulty(m.Difficulty, m.randomDifficultyCh)
	sendDifficulty(m.Difficulty, m.patrolDifficultyCh)

	return waitForEvent(m.eventCh)
}

func waitForEvent(eventCh <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-eventCh
		if !ok {
			return workersStoppedMsg{}
		}

		return msg
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.GameOver {
		switch msg := msg.(type) {
		case tea.KeyMsg:
			switch msg.String() {
			case "q", "esc", "ctrl+c", "enter":
				m.cancel()
				return m, tea.Quit
			}
		case workersStoppedMsg:
			m.workersStopped = true
			return m, nil
		}

		return m, nil
	}

	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "esc", "ctrl+c":
			m.Message = "Você saiu do jogo."
			m.GameOver = true
			m.cancel()
			return m, tea.Quit

		case "up", "w":
			m.movePlayer(0, -1)

		case "down", "s":
			m.movePlayer(0, 1)

		case "left", "a":
			m.movePlayer(-1, 0)

		case "right", "d":
			m.movePlayer(1, 0)
		}

		collected := m.collectItems()

		if collected {
			m.updateDifficulty()
			sendDifficulty(m.Difficulty, m.randomDifficultyCh)
			sendDifficulty(m.Difficulty, m.patrolDifficultyCh)
		}

		m.checkCollisions()

		if m.Score >= winScore {
			m.Message = "Você venceu! Coletou itens suficientes."
			m.GameOver = true
			m.cancel()
			return m, nil
		}

		if m.GameOver {
			m.cancel()
			return m, nil
		}

		return m, nil

	case clockMsg:
		m.TimeLeft--

		if m.TimeLeft <= 0 {
			m.TimeLeft = 0
			m.Message = "Tempo esgotado!"
			m.GameOver = true
			m.cancel()
			return m, waitForEvent(m.eventCh)
		}

		return m, waitForEvent(m.eventCh)

	case spawnMsg:
		m.addItem(msg.Pos)
		return m, waitForEvent(m.eventCh)

	case enemyMoveMsg:
		m.moveEnemy(msg.EntityID, msg.DX, msg.DY)
		m.checkCollisions()

		if m.GameOver {
			m.cancel()
			return m, waitForEvent(m.eventCh)
		}

		return m, waitForEvent(m.eventCh)

	case workersStoppedMsg:
		m.workersStopped = true
		return m, nil
	}

	return m, nil
}

func (m model) View() string {
	var b strings.Builder

	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("15"))

	helpStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("245"))

	wallStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("240"))

	floorStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("238"))

	playerStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("10"))

	itemStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("14"))

	randomEnemyStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("9"))

	patrolEnemyStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("11"))

	dangerStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("9"))

	goodStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("10"))

	grid := make([][]string, height)

	for y := 0; y < height; y++ {
		grid[y] = make([]string, width)

		for x := 0; x < width; x++ {
			if y == 0 || y == height-1 || x == 0 || x == width-1 {
				grid[y][x] = wallStyle.Render("█")
			} else {
				grid[y][x] = floorStyle.Render("·")
			}
		}
	}

	for _, item := range m.Items {
		grid[item.Y][item.X] = itemStyle.Render("◆")
	}

	for id, enemy := range m.Enemies {
		switch id {
		case "RANDOM":
			grid[enemy.Y][enemy.X] = randomEnemyStyle.Render("●")
		case "PATROL":
			grid[enemy.Y][enemy.X] = patrolEnemyStyle.Render("●")
		}
	}

	grid[m.Player.Y][m.Player.X] = playerStyle.Render("●")

	b.WriteString(titleStyle.Render("=== Terminal Concurrency Game ==="))
	b.WriteString("\n")
	b.WriteString(helpStyle.Render("WASD/setas: mover | Q/ESC: sair"))
	b.WriteString("\n\n")

	b.WriteString(fmt.Sprintf(
		"Score: %s | Tempo: %s | Vidas: %s | Dificuldade: %s\n",
		goodStyle.Render(fmt.Sprintf("%d/%d", m.Score, winScore)),
		dangerStyle.Render(fmt.Sprintf("%ds", m.TimeLeft)),
		dangerStyle.Render(fmt.Sprintf("%d", m.Lives)),
		goodStyle.Render(fmt.Sprintf("%d", m.Difficulty)),
	))

	b.WriteString("Mensagem: ")
	b.WriteString(m.Message)
	b.WriteString("\n")

	if m.workersStopped {
		b.WriteString(helpStyle.Render("Goroutines encerradas com segurança."))
		b.WriteString("\n")
	}

	b.WriteString("\n")

	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			b.WriteString(grid[y][x])
		}
		b.WriteRune('\n')
	}

	b.WriteString("\n")
	b.WriteString(playerStyle.Render("●"))
	b.WriteString(" jogador  ")
	b.WriteString(itemStyle.Render("◆"))
	b.WriteString(" item  ")
	b.WriteString(randomEnemyStyle.Render("●"))
	b.WriteString(" inimigo vermelho  ")
	b.WriteString(patrolEnemyStyle.Render("●"))
	b.WriteString(" inimigo amarelo\n")

	if m.GameOver {
		b.WriteString("\n")
		b.WriteString(dangerStyle.Render("FIM DE JOGO"))
		b.WriteString("\n")
		b.WriteString(helpStyle.Render("Pressione ENTER, Q ou ESC para sair."))
		b.WriteString("\n")
	}

	return b.String()
}

func runClock(ctx context.Context, wg *sync.WaitGroup, eventCh chan<- tea.Msg) {
	defer wg.Done()

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case <-ticker.C:
			sendEvent(ctx, eventCh, clockMsg{})
		}
	}
}

func runItemSpawner(ctx context.Context, wg *sync.WaitGroup, eventCh chan<- tea.Msg) {
	defer wg.Done()

	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	ticker := time.NewTicker(1300 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case <-ticker.C:
			pos := Position{
				X: r.Intn(width-2) + 1,
				Y: r.Intn(height-2) + 1,
			}

			sendEvent(ctx, eventCh, spawnMsg{Pos: pos})
		}
	}
}

func runRandomEnemy(
	ctx context.Context,
	wg *sync.WaitGroup,
	eventCh chan<- tea.Msg,
	difficultyCh <-chan int,
) {
	defer wg.Done()

	r := rand.New(rand.NewSource(time.Now().UnixNano() + 10))
	difficulty := 1

	ticker := time.NewTicker(randomEnemySpeed(difficulty))
	defer ticker.Stop()

	directions := []Position{
		{X: 0, Y: -1},
		{X: 0, Y: 1},
		{X: -1, Y: 0},
		{X: 1, Y: 0},
	}

	for {
		select {
		case <-ctx.Done():
			return

		case newDifficulty := <-difficultyCh:
			difficulty = newDifficulty
			ticker.Reset(randomEnemySpeed(difficulty))

		case <-ticker.C:
			dir := directions[r.Intn(len(directions))]

			sendEvent(ctx, eventCh, enemyMoveMsg{
				EntityID: "RANDOM",
				DX:       dir.X,
				DY:       dir.Y,
			})
		}
	}
}

func runPatrolEnemy(
	ctx context.Context,
	wg *sync.WaitGroup,
	eventCh chan<- tea.Msg,
	difficultyCh <-chan int,
) {
	defer wg.Done()

	difficulty := 1
	direction := 1
	steps := 0

	ticker := time.NewTicker(patrolEnemySpeed(difficulty))
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case newDifficulty := <-difficultyCh:
			difficulty = newDifficulty
			ticker.Reset(patrolEnemySpeed(difficulty))

		case <-ticker.C:
			steps++

			if steps%12 == 0 {
				direction *= -1
			}

			sendEvent(ctx, eventCh, enemyMoveMsg{
				EntityID: "PATROL",
				DX:       direction,
				DY:       0,
			})
		}
	}
}

func sendEvent(ctx context.Context, eventCh chan<- tea.Msg, msg tea.Msg) {
	select {
	case eventCh <- msg:
	case <-ctx.Done():
	}
}

func sendDifficulty(difficulty int, difficultyCh chan int) {
	select {
	case difficultyCh <- difficulty:
	default:
		select {
		case <-difficultyCh:
		default:
		}

		difficultyCh <- difficulty
	}
}

func (m *model) movePlayer(dx int, dy int) {
	m.Player.X = clamp(m.Player.X+dx, 1, width-2)
	m.Player.Y = clamp(m.Player.Y+dy, 1, height-2)
}

func (m *model) moveEnemy(entityID string, dx int, dy int) {
	pos, exists := m.Enemies[entityID]

	if !exists {
		return
	}

	pos.X = clamp(pos.X+dx, 1, width-2)
	pos.Y = clamp(pos.Y+dy, 1, height-2)

	m.Enemies[entityID] = pos
}

func (m *model) collectItems() bool {
	remaining := make([]Position, 0, len(m.Items))
	collected := false

	for _, item := range m.Items {
		if item == m.Player {
			m.Score++
			m.Message = "Item coletado! A dificuldade aumentou."
			collected = true
			continue
		}

		remaining = append(remaining, item)
	}

	m.Items = remaining

	return collected
}

func (m *model) addItem(item Position) {
	if len(m.Items) >= maxItems {
		return
	}

	if item == m.Player {
		return
	}

	for _, enemy := range m.Enemies {
		if item == enemy {
			return
		}
	}

	for _, existing := range m.Items {
		if item == existing {
			return
		}
	}

	m.Items = append(m.Items, item)
}

func (m *model) checkCollisions() {
	for _, enemy := range m.Enemies {
		if enemy == m.Player {
			m.Lives--

			if m.Lives <= 0 {
				m.Lives = 0
				m.Message = "Você perdeu todas as vidas!"
				m.GameOver = true
				return
			}

			m.Player = Position{X: width / 2, Y: height / 2}
			m.Message = fmt.Sprintf("Você encostou em um inimigo! Vidas restantes: %d", m.Lives)
			return
		}
	}
}

func (m *model) updateDifficulty() {
	newDifficulty := 1 + m.Score/2

	if newDifficulty > 5 {
		newDifficulty = 5
	}

	m.Difficulty = newDifficulty
}

func randomEnemySpeed(difficulty int) time.Duration {
	speed := 350 - difficulty*40

	if speed < 120 {
		speed = 120
	}

	return time.Duration(speed) * time.Millisecond
}

func patrolEnemySpeed(difficulty int) time.Duration {
	speed := 220 - difficulty*25

	if speed < 90 {
		speed = 90
	}

	return time.Duration(speed) * time.Millisecond
}

func clamp(value int, min int, max int) int {
	if value < min {
		return min
	}

	if value > max {
		return max
	}

	return value
}
