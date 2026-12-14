package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"aiprofileswitcher/internal/claude"
	"aiprofileswitcher/internal/config"
	"aiprofileswitcher/internal/profile"
	"aiprofileswitcher/internal/provider"
	"aiprofileswitcher/internal/secret"
	"aiprofileswitcher/internal/service"
)

type screen int

const (
	screenMain screen = iota
	screenEditor
	screenPicker
	screenSettings
	screenToken
	screenConfirmApply
	screenConfirmDelete
)

var claudeAliases = []string{"opusplan", "opus", "sonnet", "haiku"}

type pickerItem struct {
	Value    string
	Title    string
	Subtitle string
	Alias    bool
	Current  bool
	Missing  bool
}

type model struct {
	svc *service.Service

	profiles  []*profile.Profile
	warnings  []string
	active    *profile.Profile
	matches   []service.ProfileMatch
	models    []provider.Model
	modelsFor string
	fromCache bool
	modelsErr error
	loading   bool
	noToken   bool

	screen screen
	width  int
	height int
	cursor int

	message string
	errMsg  string

	// editor
	edit             *profile.Profile
	editOriginalName string
	editCursor       int
	nameInput        textinput.Model
	nameFocused      bool
	baseURLInput     textinput.Model
	baseURLFocused   bool

	// picker
	pickerKey      string
	pickerSearch   textinput.Model
	pickerAll      bool
	pickerItems    []pickerItem
	pickerFiltered []pickerItem
	pickerCursor   int
	pickerOffset   int

	// settings
	settingsFocus int
	profilesInput textinput.Model
	settingsInput textinput.Model

	// token
	tokenInput    textinput.Model
	tokenProvider string

	// confirmations
	pendingProfile *profile.Profile
	pendingDelete  *profile.Profile
	diff           []claude.Change
}

type reloadMsg struct {
	profiles    []*profile.Profile
	warnings    []string
	active      *profile.Profile
	matches     []service.ProfileMatch
	profilesErr error
	settingsErr error
}

type modelsMsg struct {
	providerID string
	models     []provider.Model
	fromCache  bool
	err        error
}

type applyMsg struct {
	name   string
	backup string
	err    error
}

// Run starts the TUI.
func Run(svc *service.Service) error {
	m := newModel(svc)
	program := tea.NewProgram(m, tea.WithAltScreen())
	_, err := program.Run()
	return err
}

func newModel(svc *service.Service) *model {
	m := &model{
		svc:           svc,
		cursor:        0,
		screen:        screenMain,
		modelsFor:     svc.ProviderID,
		profilesInput: newInput("profiles directory", 200),
		settingsInput: newInput("settings.json path", 200),
		nameInput:     newInput("profile name", 80),
		baseURLInput:  newInput("https://api.example.com/anthropic", 300),
		pickerSearch:  newInput("search models", 80),
		tokenInput:    newInput("API token", 300),
		tokenProvider: svc.ProviderID,
	}
	m.tokenInput.EchoMode = textinput.EchoPassword
	m.tokenInput.EchoCharacter = '•'

	m.profiles, m.warnings, _ = svc.ListProfiles()
	m.matches, _ = svc.MatchProfiles(m.profiles)
	for _, match := range m.matches {
		if match.Exact {
			m.active = match.Profile
			break
		}
	}
	if m.active != nil && m.active.Provider != "" {
		m.modelsFor = m.active.Provider
	}
	m.tokenProvider = m.modelsFor
	m.refreshNoToken()
	m.profilesInput.SetValue(svc.Cfg.ProfilesDir)
	m.settingsInput.SetValue(svc.Cfg.SettingsPath)

	if m.noToken {
		m.screen = screenToken
		m.tokenInput.Focus()
		m.message = "Вставьте API-токен " + svc.ProviderLabel(m.modelsFor) + " и нажмите Enter."
	}
	if len(m.profiles) > 0 {
		m.cursor = 0
		for i, p := range m.profiles {
			if m.active != nil && p.Name == m.active.Name {
				m.cursor = i
				break
			}
		}
	}
	return m
}

func newInput(placeholder string, limit int) textinput.Model {
	in := textinput.New()
	in.Placeholder = placeholder
	in.CharLimit = limit
	in.Width = 60
	in.Prompt = "› "
	return in
}

func (m *model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.reloadCmd()}
	if !m.noToken {
		m.loading = true
		cmds = append(cmds, m.modelsCmdFor(m.modelsFor, false))
	}
	cmds = append(cmds, textinput.Blink)
	return tea.Batch(cmds...)
}

func (m *model) reloadCmd() tea.Cmd {
	svc := m.svc
	return func() tea.Msg {
		profiles, warnings, profilesErr := svc.ListProfiles()
		if profilesErr != nil {
			return reloadMsg{profilesErr: profilesErr}
		}
		_, settingsErr := svc.Current()
		matches, _ := svc.MatchProfiles(profiles)
		var active *profile.Profile
		for _, match := range matches {
			if match.Exact {
				active = match.Profile
				break
			}
		}
		return reloadMsg{
			profiles:    profiles,
			warnings:    warnings,
			active:      active,
			matches:     matches,
			settingsErr: settingsErr,
		}
	}
}

func (m *model) modelsCmd(refresh bool) tea.Cmd {
	return m.modelsCmdFor(m.modelsFor, refresh)
}

func (m *model) modelsCmdFor(providerID string, refresh bool) tea.Cmd {
	svc := m.svc
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		models, fromCache, err := svc.ModelsFor(ctx, providerID, refresh)
		return modelsMsg{providerID: providerID, models: models, fromCache: fromCache, err: err}
	}
}

func (m *model) applyCmd(p *profile.Profile) tea.Cmd {
	svc := m.svc
	return func() tea.Msg {
		res, err := svc.ApplyProfile(p)
		return applyMsg{name: p.Name, backup: res.Backup, err: err}
	}
}

func (m *model) prefixFor(providerID string) string {
	if pcfg, ok := m.svc.Cfg.Provider(providerID); ok {
		return pcfg.ModelPrefix
	}
	if m.svc.Provider != nil && m.svc.ProviderID == providerID {
		return m.svc.Provider.Prefix()
	}
	return m.svc.ProviderCfg.ModelPrefix
}

func (m *model) modelLabel(value, providerID string) (string, bool) {
	if value == "" {
		return "", false
	}
	if isAlias(value) {
		return "Claude Code alias", true
	}
	if providerID != m.modelsFor {
		return "", false
	}
	if mo, ok := provider.FindModel(m.models, m.prefixFor(providerID), value); ok {
		return mo.DisplayName(), true
	}
	return "", false
}

func isAlias(value string) bool {
	for _, a := range claudeAliases {
		if value == a {
			return true
		}
	}
	return false
}

func (m *model) selectedProfile() *profile.Profile {
	if m.cursor < 0 || m.cursor >= len(m.profiles) {
		return nil
	}
	return m.profiles[m.cursor]
}

func (m *model) matchFor(p *profile.Profile) service.ProfileMatch {
	for _, match := range m.matches {
		if match.Profile == p || (match.Profile != nil && p != nil && match.Profile.Name == p.Name) {
			return match
		}
	}
	return service.ProfileMatch{Profile: p, Total: len(profile.EnvKeys)}
}

func (m *model) setMessage(format string, args ...any) {
	m.message = fmt.Sprintf(format, args...)
	m.errMsg = ""
}

func (m *model) setError(format string, args ...any) {
	m.errMsg = fmt.Sprintf(format, args...)
	m.message = ""
}

func (m *model) profileDiff(p *profile.Profile) ([]claude.Change, error) {
	return m.svc.DiffProfile(p)
}

func (m *model) openEditor(p *profile.Profile, originalName string) {
	m.edit = p.Clone()
	m.editOriginalName = originalName
	m.editCursor = 0
	m.nameFocused = p.Name == "" && originalName == ""
	m.nameInput.SetValue(p.Name)
	if m.nameFocused {
		m.nameInput.Focus()
	} else {
		m.nameInput.Blur()
	}
	m.baseURLFocused = false
	m.baseURLInput.SetValue(m.effectiveBaseURL(m.edit))
	m.baseURLInput.Blur()
	m.screen = screenEditor
	m.errMsg = ""
	m.message = ""
}

func (m *model) effectiveBaseURL(p *profile.Profile) string {
	if p == nil {
		return ""
	}
	if strings.TrimSpace(p.BaseURL) != "" {
		return p.BaseURL
	}
	return m.svc.ProviderBaseURL(p.Provider)
}

func (m *model) editorFieldCount() int {
	return len(profile.EnvKeys) + 3 // name, provider, base URL, models
}

func (m *model) cycleProvider(delta int) {
	if m.edit == nil {
		return
	}
	ids := m.svc.ProviderIDs()
	if len(ids) == 0 {
		return
	}
	index := -1
	for i, id := range ids {
		if id == m.edit.Provider {
			index = i
			break
		}
	}
	if index < 0 {
		index = 0
	} else {
		index = (index + delta + len(ids)) % len(ids)
	}
	m.edit.Provider = ids[index]
	m.baseURLInput.SetValue(m.svc.ProviderBaseURL(ids[index]))
	m.setMessage("Провайдер: %s", m.svc.ProviderLabel(ids[index]))
}

func (m *model) openPicker(key string) tea.Cmd {
	m.pickerKey = key
	m.pickerAll = false
	m.pickerSearch.SetValue("")
	m.pickerSearch.Focus()
	m.pickerCursor = 0
	m.pickerOffset = 0
	m.errMsg = ""

	var cmd tea.Cmd
	if m.edit != nil && m.edit.Provider != m.modelsFor {
		m.modelsFor = m.edit.Provider
		m.models = nil
		m.fromCache = false
		m.modelsErr = nil
		if m.svc.ProviderNeedsToken(m.edit.Provider) {
			token, _, _ := m.svc.TokenFor(m.edit.Provider)
			if token == "" {
				m.modelsErr = provider.ErrNoToken
			} else {
				m.loading = true
				cmd = m.modelsCmdFor(m.edit.Provider, false)
			}
		} else {
			m.loading = true
			cmd = m.modelsCmdFor(m.edit.Provider, false)
		}
	}
	m.buildPicker()
	m.screen = screenPicker
	return cmd
}

func (m *model) pickerProvider() string {
	if m.edit != nil {
		return m.edit.Provider
	}
	return m.modelsFor
}

// syncCatalogProvider switches the loaded catalog to the selected profile's
// provider. Profiles from different providers keep separate model ids.
func (m *model) syncCatalogProvider() tea.Cmd {
	p := m.selectedProfile()
	if p == nil || p.Provider == "" || p.Provider == m.modelsFor {
		return nil
	}
	m.modelsFor = p.Provider
	m.models = nil
	m.modelsErr = nil
	m.fromCache = false
	m.refreshNoToken()
	if m.noToken {
		m.modelsErr = provider.ErrNoToken
		return nil
	}
	m.loading = true
	return m.modelsCmdFor(p.Provider, false)
}

func (m *model) buildPicker() {
	prefix := m.prefixFor(m.pickerProvider())
	items := make([]pickerItem, 0, len(m.models)+len(claudeAliases)+1)

	if m.pickerKey == "ANTHROPIC_MODEL" {
		for _, alias := range claudeAliases {
			items = append(items, pickerItem{
				Value:    alias,
				Title:    "Claude Code: " + alias,
				Subtitle: "встроенный алиас Claude Code",
				Alias:    true,
			})
		}
	}

	for _, mo := range provider.ChatModels(m.models, !m.pickerAll) {
		items = append(items, pickerItem{
			Value:    provider.FullID(prefix, mo.ID),
			Title:    mo.DisplayName(),
			Subtitle: modelSubtitle(mo),
		})
	}

	current := ""
	if m.edit != nil {
		current = m.edit.Models[m.pickerKey]
	}
	found := false
	for _, item := range items {
		if item.Value == current {
			found = true
			break
		}
	}
	if current != "" && !found {
		items = append([]pickerItem{{
			Value:    current,
			Title:    current,
			Subtitle: "текущее значение, нет в каталоге",
			Current:  true,
			Missing:  true,
		}}, items...)
	}
	for i := range items {
		if items[i].Value == current {
			items[i].Current = true
		}
	}

	m.pickerItems = items
	m.filterPicker()
	for i, item := range m.pickerFiltered {
		if item.Current {
			m.pickerCursor = i
			break
		}
	}
	m.ensurePickerVisible()
}

func modelSubtitle(m provider.Model) string {
	var parts []string
	parts = append(parts, m.ID)
	if m.Context > 0 {
		parts = append(parts, fmt.Sprintf("%dk ctx", m.Context/1000))
	}
	if m.Free {
		parts = append(parts, "free")
	}
	if !m.Tools {
		parts = append(parts, "no tools")
	}
	return strings.Join(parts, " · ")
}

func (m *model) filterPicker() {
	q := strings.ToLower(strings.TrimSpace(m.pickerSearch.Value()))
	if q == "" {
		m.pickerFiltered = append([]pickerItem(nil), m.pickerItems...)
	} else {
		m.pickerFiltered = m.pickerFiltered[:0]
		for _, item := range m.pickerItems {
			haystack := strings.ToLower(item.Title + " " + item.Subtitle + " " + item.Value)
			if strings.Contains(haystack, q) {
				m.pickerFiltered = append(m.pickerFiltered, item)
			}
		}
	}
	if m.pickerCursor >= len(m.pickerFiltered) {
		m.pickerCursor = len(m.pickerFiltered) - 1
	}
	if m.pickerCursor < 0 {
		m.pickerCursor = 0
	}
	m.ensurePickerVisible()
}

func (m *model) movePickerCursor(delta int) {
	if len(m.pickerFiltered) == 0 {
		return
	}
	m.pickerCursor += delta
	if m.pickerCursor < 0 {
		m.pickerCursor = 0
	}
	if m.pickerCursor >= len(m.pickerFiltered) {
		m.pickerCursor = len(m.pickerFiltered) - 1
	}
	m.ensurePickerVisible()
}

// pickerVisibleItems returns how many two-line items fit into the picker panel.
func (m *model) pickerVisibleItems() int {
	if len(m.pickerFiltered) == 0 {
		return 0
	}
	maxLines := m.bodyHeight() - 2 // panel border
	header := 5                    // title, label, blank, search, blank
	if m.modelsErr != nil {
		header += 4 // warning, error text, hint, blank
	}
	footer := 2 // blank + status line
	visible := (maxLines - header - footer) / 2
	if visible < 1 {
		visible = 1
	}
	return visible
}

func (m *model) pickerPageSize() int {
	size := m.pickerVisibleItems() - 1
	if size < 1 {
		size = 1
	}
	return size
}

func (m *model) ensurePickerVisible() {
	visible := m.pickerVisibleItems()
	if visible <= 0 {
		m.pickerOffset = 0
		return
	}
	if m.pickerCursor < m.pickerOffset {
		m.pickerOffset = m.pickerCursor
	}
	if m.pickerCursor >= m.pickerOffset+visible {
		m.pickerOffset = m.pickerCursor - visible + 1
	}
	maxStart := len(m.pickerFiltered) - visible
	if maxStart < 0 {
		maxStart = 0
	}
	if m.pickerOffset > maxStart {
		m.pickerOffset = maxStart
	}
	if m.pickerOffset < 0 {
		m.pickerOffset = 0
	}
}

func (m *model) applySelected() tea.Cmd {
	if m.pendingProfile == nil {
		return nil
	}
	p := m.pendingProfile
	return m.applyCmd(p)
}

func (m *model) refreshNoToken() {
	m.noToken = false
	if !m.svc.ProviderNeedsToken(m.modelsFor) {
		return
	}
	token, _, err := m.svc.TokenFor(m.modelsFor)
	m.noToken = err != nil || token == ""
}

func (m *model) tokenSourceLabel(providerID string) string {
	if providerID == "" {
		providerID = m.tokenProvider
	}
	token, source, err := m.svc.TokenFor(providerID)
	if err != nil {
		return "ошибка: " + err.Error()
	}
	if !m.svc.ProviderNeedsToken(providerID) && token == "" {
		return "не требуется"
	}
	if token == "" {
		return "не настроен"
	}
	return fmt.Sprintf("%s · %s", source, secret.Mask(token))
}

func (m *model) countModels() int {
	return len(provider.ChatModels(m.models, true))
}

func (m *model) statusLine() string {
	switch {
	case m.errMsg != "":
		return errorStyle.Render(m.errMsg)
	case m.message != "":
		return successStyle.Render(m.message)
	case m.loading:
		return mutedStyle.Render("Загружаю каталог моделей…")
	case m.noToken:
		return mutedStyle.Render("Токен не настроен. Нажмите t, чтобы добавить.")
	case m.modelsErr != nil:
		return errorStyle.Render("Модели: " + m.modelsErr.Error())
	default:
		parts := make([]string, 0, 4)
		parts = append(parts, "Провайдер: "+m.modelsFor)
		switch {
		case m.active != nil:
			parts = append(parts, "Профиль: "+m.active.Name)
		case len(m.profiles) > 0:
			parts = append(parts, "Профиль не определён")
		}
		parts = append(parts, fmt.Sprintf("Моделей: %d", m.countModels()))
		switch {
		case m.noToken:
			parts = append(parts, "токен: нужен")
		case !m.svc.ProviderNeedsToken(m.modelsFor):
			parts = append(parts, "токен: не требуется")
		default:
			parts = append(parts, "токен: настроен")
		}
		return mutedStyle.Render(truncate(strings.Join(parts, " · "), m.width))
	}
}

func (m *model) settingsPath() string {
	if m.svc.Cfg == nil {
		return ""
	}
	return config.Expand(m.svc.Cfg.SettingsPath)
}
