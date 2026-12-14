package tui

import (
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"aiprofileswitcher/internal/config"
	"aiprofileswitcher/internal/profile"
	"aiprofileswitcher/internal/provider"
)

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ensurePickerVisible()
		return m, nil

	case reloadMsg:
		if msg.profilesErr != nil {
			m.setError("Профили: %v", msg.profilesErr)
		} else {
			m.profiles = msg.profiles
			m.warnings = msg.warnings
			m.active = msg.active
			m.matches = msg.matches
			if m.cursor >= len(m.profiles) {
				m.cursor = len(m.profiles) - 1
			}
			if m.cursor < 0 {
				m.cursor = 0
			}
		}
		if msg.settingsErr != nil {
			m.setError("settings.json: %v", msg.settingsErr)
		}
		return m, m.syncCatalogProvider()

	case modelsMsg:
		if msg.providerID != "" && msg.providerID != m.modelsFor {
			return m, nil
		}
		m.loading = false
		m.fromCache = msg.fromCache
		m.message = ""
		if msg.err != nil {
			m.modelsErr = msg.err
			if errors.Is(msg.err, provider.ErrNoToken) {
				m.noToken = true
			}
			// A stale cache is still useful when the network is down.
			if len(msg.models) > 0 {
				m.models = msg.models
			}
		} else {
			m.models = msg.models
			m.modelsErr = nil
			m.errMsg = ""
			m.noToken = false
			if m.screen == screenPicker {
				m.buildPicker()
			}
		}
		return m, nil

	case applyMsg:
		if msg.err != nil {
			m.screen = screenMain
			m.pendingProfile = nil
			m.diff = nil
			m.setError("Не удалось применить: %v", msg.err)
			return m, m.reloadCmd()
		}
		m.screen = screenMain
		m.pendingProfile = nil
		m.diff = nil
		m.setMessage("Применён %q. Бэкап: %s", msg.name, msg.backup)
		return m, m.reloadCmd()

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		switch m.screen {
		case screenMain:
			return m.updateMain(msg)
		case screenEditor:
			return m.updateEditor(msg)
		case screenPicker:
			return m.updatePicker(msg)
		case screenSettings:
			return m.updateSettings(msg)
		case screenToken:
			return m.updateToken(msg)
		case screenConfirmApply:
			return m.updateConfirmApply(msg)
		case screenConfirmDelete:
			return m.updateConfirmDelete(msg)
		}
	}
	return m, nil
}

func (m *model) updateMain(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m, tea.Quit

	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
		return m, m.syncCatalogProvider()

	case "down", "j":
		if m.cursor < len(m.profiles)-1 {
			m.cursor++
		}
		return m, m.syncCatalogProvider()

	case "g", "home":
		m.cursor = 0
		return m, m.syncCatalogProvider()

	case "G", "end":
		if len(m.profiles) > 0 {
			m.cursor = len(m.profiles) - 1
		}
		return m, m.syncCatalogProvider()

	case "enter":
		p := m.selectedProfile()
		if p == nil {
			m.setError("Сначала создайте профиль: n")
			return m, nil
		}
		diff, err := m.profileDiff(p)
		if err != nil {
			m.setError("Не удалось подготовить профиль: %v", err)
			return m, nil
		}
		m.pendingProfile = p
		m.diff = diff
		m.screen = screenConfirmApply
		return m, nil

	case "n":
		m.openEditor(profile.New("", m.svc.ProviderID), "")
		return m, nil

	case "e":
		p := m.selectedProfile()
		if p == nil {
			m.setError("Нет профиля для редактирования")
			return m, nil
		}
		m.openEditor(p, p.Name)
		return m, nil

	case "d":
		p := m.selectedProfile()
		if p == nil {
			return m, nil
		}
		m.pendingDelete = p
		m.screen = screenConfirmDelete
		return m, nil

	case "r":
		providerID := m.modelsFor
		if p := m.selectedProfile(); p != nil && p.Provider != "" {
			providerID = p.Provider
		}
		m.modelsFor = providerID
		m.loading = true
		m.modelsErr = nil
		m.setMessage("Обновляю каталог моделей…")
		return m, m.modelsCmdFor(providerID, true)

	case "t":
		m.tokenProvider = m.svc.ProviderID
		if p := m.selectedProfile(); p != nil {
			m.tokenProvider = p.Provider
		}
		m.screen = screenToken
		m.tokenInput.SetValue("")
		m.tokenInput.Focus()
		m.errMsg = ""
		m.message = ""
		return m, nil

	case "s":
		m.screen = screenSettings
		m.settingsFocus = 0
		m.profilesInput.SetValue(m.svc.Cfg.ProfilesDir)
		m.settingsInput.SetValue(m.svc.Cfg.SettingsPath)
		m.profilesInput.Focus()
		m.settingsInput.Blur()
		m.errMsg = ""
		m.message = ""
		return m, nil

	case "esc":
		m.message = ""
		m.errMsg = ""
		return m, nil
	}
	return m, nil
}

func (m *model) updateEditor(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.nameFocused {
		switch msg.String() {
		case "esc":
			m.nameFocused = false
			m.nameInput.Blur()
			return m, nil
		case "enter":
			m.nameFocused = false
			m.nameInput.Blur()
			m.editCursor = 1
			return m, nil
		case "ctrl+s":
			m.nameFocused = false
			m.nameInput.Blur()
			m.saveEditor()
			if m.screen == screenMain {
				return m, m.reloadCmd()
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.nameInput, cmd = m.nameInput.Update(msg)
		return m, cmd
	}

	if m.baseURLFocused {
		switch msg.String() {
		case "esc":
			m.baseURLFocused = false
			m.baseURLInput.Blur()
			return m, nil
		case "enter":
			m.baseURLFocused = false
			m.baseURLInput.Blur()
			m.editCursor = 3
			return m, nil
		case "ctrl+s":
			m.baseURLFocused = false
			m.baseURLInput.Blur()
			m.saveEditor()
			if m.screen == screenMain {
				return m, m.reloadCmd()
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.baseURLInput, cmd = m.baseURLInput.Update(msg)
		return m, cmd
	}

	switch msg.String() {
	case "esc":
		m.screen = screenMain
		m.edit = nil
		m.errMsg = ""
		return m, nil

	case "up", "k":
		if m.editCursor > 0 {
			m.editCursor--
		}
		return m, nil

	case "down", "j":
		if m.editCursor < m.editorFieldCount()-1 {
			m.editCursor++
		}
		return m, nil

	case "tab":
		m.editCursor = (m.editCursor + 1) % m.editorFieldCount()
		return m, nil

	case "shift+tab":
		m.editCursor--
		if m.editCursor < 0 {
			m.editCursor = m.editorFieldCount() - 1
		}
		return m, nil

	case "left", "right":
		if m.editCursor == 1 {
			delta := 1
			if msg.String() == "left" {
				delta = -1
			}
			m.cycleProvider(delta)
		}
		return m, nil

	case "enter":
		switch {
		case m.editCursor == 0:
			m.nameFocused = true
			m.nameInput.Focus()
		case m.editCursor == 1:
			m.cycleProvider(1)
		case m.editCursor == 2:
			m.baseURLFocused = true
			m.baseURLInput.Focus()
		default:
			return m, m.openPicker(profile.EnvKeys[m.editCursor-3])
		}
		return m, nil

	case "ctrl+s":
		m.saveEditor()
		if m.screen == screenMain {
			return m, m.reloadCmd()
		}
		return m, nil

	case "x":
		if m.editCursor >= 3 && m.edit != nil {
			delete(m.edit.Models, profile.EnvKeys[m.editCursor-3])
		}
		return m, nil
	}
	return m, nil
}

func (m *model) saveEditor() {
	if m.edit == nil {
		return
	}
	m.edit.Name = strings.TrimSpace(m.nameInput.Value())
	baseURL := strings.TrimSpace(m.baseURLInput.Value())
	if config.SameBaseURL(baseURL, m.svc.ProviderBaseURL(m.edit.Provider)) {
		baseURL = ""
	}
	m.edit.BaseURL = baseURL
	if err := m.edit.Validate(); err != nil {
		m.setError("Проверьте профиль: %v", err)
		return
	}
	if existing, err := m.svc.Profiles.Find(m.edit.Name); err == nil &&
		profile.Slugify(existing.Name) != profile.Slugify(m.editOriginalName) {
		m.setError("Профиль %q уже существует", existing.Name)
		return
	}
	if err := m.svc.SaveProfile(m.edit, m.editOriginalName); err != nil {
		m.setError("Не удалось сохранить: %v", err)
		return
	}
	m.screen = screenMain
	m.message = fmt.Sprintf("Профиль %q сохранён.", m.edit.Name)
	m.errMsg = ""
	m.edit = nil
}

func (m *model) updatePicker(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.screen = screenEditor
		m.pickerSearch.Blur()
		return m, nil

	case "up", "k":
		m.movePickerCursor(-1)
		return m, nil

	case "down", "j":
		m.movePickerCursor(1)
		return m, nil

	case "pgup":
		m.movePickerCursor(-m.pickerPageSize())
		return m, nil

	case "pgdown":
		m.movePickerCursor(m.pickerPageSize())
		return m, nil

	case "home":
		m.pickerCursor = 0
		m.ensurePickerVisible()
		return m, nil

	case "end":
		if len(m.pickerFiltered) > 0 {
			m.pickerCursor = len(m.pickerFiltered) - 1
		}
		m.ensurePickerVisible()
		return m, nil

	case "enter":
		if len(m.pickerFiltered) == 0 || m.edit == nil {
			return m, nil
		}
		item := m.pickerFiltered[m.pickerCursor]
		m.edit.Models[m.pickerKey] = item.Value
		m.screen = screenEditor
		m.pickerSearch.Blur()
		m.setMessage("%s: %s", profile.EnvLabels[m.pickerKey], item.Value)
		return m, nil

	case "a":
		m.pickerAll = !m.pickerAll
		m.buildPicker()
		return m, nil

	case "ctrl+r":
		m.loading = true
		m.modelsErr = nil
		return m, m.modelsCmd(true)
	}

	var cmd tea.Cmd
	m.pickerSearch, cmd = m.pickerSearch.Update(msg)
	m.filterPicker()
	return m, cmd
}

func (m *model) updateSettings(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.profilesInput.Blur()
		m.settingsInput.Blur()
		m.screen = screenMain
		m.errMsg = ""
		return m, nil

	case "up", "k":
		if m.settingsFocus > 0 {
			m.settingsFocus--
		}
		m.focusSettingsField()
		return m, nil

	case "down", "j":
		if m.settingsFocus < 2 {
			m.settingsFocus++
		}
		m.focusSettingsField()
		return m, nil

	case "tab":
		m.settingsFocus = (m.settingsFocus + 1) % 3
		m.focusSettingsField()
		return m, nil

	case "shift+tab":
		m.settingsFocus--
		if m.settingsFocus < 0 {
			m.settingsFocus = 2
		}
		m.focusSettingsField()
		return m, nil

	case "left", "right":
		if m.settingsFocus == 2 {
			m.cycleDefaultProvider(msg.String() == "right")
		}
		return m, nil

	case "enter":
		if m.settingsFocus == 2 {
			m.cycleDefaultProvider(true)
			return m, nil
		}
		cmd := m.saveSettings()
		if m.screen == screenMain {
			return m, tea.Batch(cmd, m.reloadCmd())
		}
		return m, cmd

	case "ctrl+s":
		cmd := m.saveSettings()
		if m.screen == screenMain {
			return m, tea.Batch(cmd, m.reloadCmd())
		}
		return m, cmd
	}

	var cmd tea.Cmd
	switch m.settingsFocus {
	case 0:
		m.profilesInput, cmd = m.profilesInput.Update(msg)
	case 1:
		m.settingsInput, cmd = m.settingsInput.Update(msg)
	}
	return m, cmd
}

func (m *model) focusSettingsField() {
	m.profilesInput.Blur()
	m.settingsInput.Blur()
	switch m.settingsFocus {
	case 0:
		m.profilesInput.Focus()
	case 1:
		m.settingsInput.Focus()
	}
}

func (m *model) cycleDefaultProvider(forward bool) {
	ids := m.svc.ProviderIDs()
	if len(ids) == 0 {
		return
	}
	index := 0
	for i, id := range ids {
		if id == m.svc.Cfg.DefaultProvider {
			index = i
			break
		}
	}
	if forward {
		index = (index + 1) % len(ids)
	} else {
		index = (index - 1 + len(ids)) % len(ids)
	}
	m.svc.Cfg.DefaultProvider = ids[index]
	m.setMessage("Провайдер по умолчанию: %s", m.svc.ProviderLabel(ids[index]))
}

func (m *model) saveSettings() tea.Cmd {
	profilesDir := config.Resolve(m.profilesInput.Value())
	settingsPath := config.Resolve(m.settingsInput.Value())
	if profilesDir == "" || settingsPath == "" {
		m.setError("Оба пути должны быть заполнены")
		return nil
	}
	oldProvider := m.svc.ProviderID
	m.svc.Cfg.ProfilesDir = profilesDir
	m.svc.Cfg.SettingsPath = settingsPath
	if err := m.svc.Cfg.Save(); err != nil {
		m.setError("Не удалось сохранить конфиг: %v", err)
		return nil
	}
	if err := m.svc.SetProvider(m.svc.Cfg.DefaultProvider); err != nil {
		m.setError("Не удалось применить конфиг: %v", err)
		return nil
	}
	if err := m.svc.Reconfigure(); err != nil {
		m.setError("Не удалось применить конфиг: %v", err)
		return nil
	}
	if oldProvider != m.svc.ProviderID {
		m.modelsFor = m.svc.ProviderID
	}
	m.refreshNoToken()
	m.profilesInput.Blur()
	m.settingsInput.Blur()
	m.screen = screenMain
	m.setMessage("Конфигурация сохранена.")
	if oldProvider != m.svc.ProviderID {
		m.models = nil
		m.modelsErr = nil
		m.fromCache = false
		if !m.noToken {
			m.loading = true
			return m.modelsCmdFor(m.modelsFor, false)
		}
	}
	return nil
}

func (m *model) updateToken(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.tokenInput.Blur()
		m.screen = screenMain
		m.errMsg = ""
		return m, nil

	case "left", "right", "p":
		ids := m.svc.ProviderIDs()
		if len(ids) == 0 {
			return m, nil
		}
		index := 0
		for i, id := range ids {
			if id == m.tokenProvider {
				index = i
				break
			}
		}
		delta := 1
		if msg.String() == "left" {
			delta = -1
		}
		index = (index + delta + len(ids)) % len(ids)
		m.tokenProvider = ids[index]
		m.tokenInput.SetValue("")
		m.setMessage("Провайдер: %s", m.svc.ProviderLabel(m.tokenProvider))
		return m, nil

	case "enter":
		token := strings.TrimSpace(m.tokenInput.Value())
		if token == "" {
			m.setError("Токен пустой")
			return m, nil
		}
		source, err := m.svc.SetTokenFor(m.tokenProvider, token)
		if err != nil {
			m.setError("Не удалось сохранить токен: %v", err)
			return m, nil
		}
		m.tokenInput.SetValue("")
		m.tokenInput.Blur()
		m.modelsFor = m.tokenProvider
		m.refreshNoToken()
		m.loading = true
		m.modelsErr = nil
		m.screen = screenMain
		m.setMessage("Токен %s сохранён (%s). Загружаю модели…", m.svc.ProviderLabel(m.tokenProvider), source)
		return m, m.modelsCmdFor(m.tokenProvider, true)

	case "ctrl+d":
		if err := m.svc.ClearTokenFor(m.tokenProvider); err != nil {
			m.setError("Не удалось удалить токен: %v", err)
			return m, nil
		}
		m.refreshNoToken()
		if m.tokenProvider == m.modelsFor {
			m.models = nil
			m.modelsErr = nil
		}
		m.setMessage("Токен %s удалён.", m.svc.ProviderLabel(m.tokenProvider))
		return m, m.reloadCmd()
	}

	var cmd tea.Cmd
	m.tokenInput, cmd = m.tokenInput.Update(msg)
	return m, cmd
}

func (m *model) updateConfirmApply(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "enter":
		if len(m.diff) == 0 {
			m.screen = screenMain
			m.pendingProfile = nil
			m.diff = nil
			m.setMessage("Настройки уже совпадают — изменений нет.")
			return m, nil
		}
		return m, m.applySelected()
	case "n", "esc":
		m.screen = screenMain
		m.pendingProfile = nil
		m.diff = nil
		return m, nil
	}
	return m, nil
}

func (m *model) updateConfirmDelete(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "enter":
		if m.pendingDelete == nil {
			m.screen = screenMain
			return m, nil
		}
		name := m.pendingDelete.Name
		if err := m.svc.Profiles.Delete(name); err != nil {
			m.screen = screenMain
			m.pendingDelete = nil
			m.setError("Не удалось удалить %q: %v", name, err)
			return m, m.reloadCmd()
		}
		m.screen = screenMain
		m.pendingDelete = nil
		m.setMessage("Профиль %q удалён.", name)
		return m, m.reloadCmd()
	case "n", "esc":
		m.screen = screenMain
		m.pendingDelete = nil
		return m, nil
	}
	return m, nil
}
