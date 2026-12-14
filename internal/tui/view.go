package tui

import (
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"aiprofileswitcher/internal/config"
	"aiprofileswitcher/internal/profile"
	"aiprofileswitcher/internal/provider"
	"aiprofileswitcher/internal/secret"
)

func (m *model) View() string {
	if m.width <= 0 {
		m.width = 100
	}
	if m.height <= 0 {
		m.height = 30
	}

	body := m.viewBody()
	header := m.header()
	footer := m.footer()
	return header + "\n" + body + "\n" + footer
}

func (m *model) viewBody() string {
	bodyH := m.bodyHeight()
	switch m.screen {
	case screenEditor:
		return m.renderFullPanel(m.editorLines(), bodyH)
	case screenPicker:
		return m.renderFullPanel(m.pickerLines(), bodyH)
	case screenSettings:
		return m.renderFullPanel(m.settingsLines(), bodyH)
	case screenToken:
		return m.renderFullPanel(m.tokenLines(), bodyH)
	case screenConfirmApply:
		return m.renderFullPanel(m.confirmApplyLines(), bodyH)
	case screenConfirmDelete:
		return m.renderFullPanel(m.confirmDeleteLines(), bodyH)
	default:
		return m.viewMain(bodyH)
	}
}

func (m *model) viewMain(bodyH int) string {
	leftW := 38
	if m.width < 90 {
		leftW = 30
	}
	rightW := m.width - leftW - 1
	if rightW < 30 {
		rightW = 30
		leftW = m.width - rightW - 1
	}
	if leftW < 20 {
		leftW = 20
	}
	left := m.renderPanel(m.mainListLines(leftW-4, bodyH-2), leftW, bodyH)
	right := m.renderPanel(m.mainDetailLines(rightW-4, bodyH-2), rightW, bodyH)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right)
}

func (m *model) header() string {
	left := titleStyle.Render("APS") + " " + mutedStyle.Render("Claude Code model profiles")
	right := ""
	if m.width >= 90 {
		right = mutedStyle.Render("settings: " + truncate(m.settingsPath(), m.width/3))
	}
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m *model) footer() string {
	help := m.helpLine()
	status := m.statusLine()
	if len(m.warnings) > 0 && m.message == "" && m.errMsg == "" {
		status = warnStyle.Render("Предупреждение: " + m.warnings[0])
	}
	return padLine(help, m.width) + "\n" + padLine(status, m.width)
}

func (m *model) helpLine() string {
	switch m.screen {
	case screenEditor:
		return mutedStyle.Render("enter изменить · ←/→ провайдер · ctrl+s сохранить · esc отмена")
	case screenPicker:
		return mutedStyle.Render("поиск · ↑/↓ выбор · enter выбрать · a все/tools · ctrl+r обновить · esc отмена")
	case screenSettings:
		return mutedStyle.Render("↑/↓ поле · ←/→ провайдер · ctrl+s сохранить · esc отмена")
	case screenToken:
		return mutedStyle.Render("enter сохранить · ←/→ провайдер · ctrl+d удалить · esc отмена")
	case screenConfirmApply:
		return mutedStyle.Render("y применить · n отмена")
	case screenConfirmDelete:
		return mutedStyle.Render("y удалить · n отмена")
	default:
		return mutedStyle.Render("↑/↓ · enter применить · n/e/d · r модели · t токен · s настройки · q выход")
	}
}

func (m *model) bodyHeight() int {
	h := m.height - 3
	if h < 6 {
		h = 6
	}
	return h
}

func (m *model) renderPanel(lines []string, outerW, outerH int) string {
	innerW := outerW - 4
	innerH := outerH - 2
	if innerW < 1 {
		innerW = 1
	}
	if innerH < 1 {
		innerH = 1
	}
	return panelStyle.Render(strings.Join(padLines(lines, innerW, innerH), "\n"))
}

func (m *model) renderFullPanel(lines []string, outerH int) string {
	return m.renderPanel(lines, m.width, outerH)
}

func (m *model) mainListLines(width, height int) []string {
	title := titleStyle.Render("Профили") + mutedStyle.Render(fmt.Sprintf("  %d", len(m.profiles)))
	lines := []string{title, ""}

	if len(m.profiles) == 0 {
		lines = append(lines,
			mutedStyle.Render("Пока нет профилей."),
			"",
			mutedStyle.Render("n — создать первый."),
			mutedStyle.Render("s — изменить папку/путь."),
			"",
			mutedStyle.Render("Папка:"),
			mutedStyle.Render(truncate(m.svc.Cfg.ProfilesDir, width)),
		)
		return padLines(lines, width, height)
	}

	listH := height - 2
	start := 0
	if listH > 0 && m.cursor >= listH {
		start = m.cursor - listH + 1
	}
	for i := start; i < len(m.profiles) && len(lines) < height; i++ {
		p := m.profiles[i]
		mark := "  "
		if m.active != nil && m.active.Name == p.Name {
			mark = "● "
		}
		line := fmt.Sprintf("%s%s", mark, p.Name)
		if i == m.cursor {
			lines = append(lines, selectedStyle.Render(fitPlain(line, width)))
		} else if m.active != nil && m.active.Name == p.Name {
			lines = append(lines, activeStyle.Render(fitPlain(line, width)))
		} else {
			lines = append(lines, fitPlain(line, width))
		}
	}
	return padLines(lines, width, height)
}

func (m *model) mainDetailLines(width, height int) []string {
	p := m.selectedProfile()
	if p == nil {
		return padLines([]string{
			titleStyle.Render("Детали"),
			"",
			mutedStyle.Render("Выберите профиль слева."),
		}, width, height)
	}

	lines := []string{
		titleStyle.Render(truncate(p.Name, width)),
		mutedStyle.Render(truncate(p.Provider+" · "+m.svc.ProviderLabel(p.Provider), width)),
	}
	if base := m.effectiveBaseURL(p); base != "" {
		lines = append(lines, mutedStyle.Render(truncate("Base URL: "+base, width)))
	}
	if m.active != nil && m.active.Name == p.Name {
		lines = append(lines, activeStyle.Render("● активен · совпадает с settings.json"))
	} else if match := m.matchFor(p); match.Matched > 0 {
		lines = append(lines, mutedStyle.Render(fmt.Sprintf("не активен · %d из %d ключей совпадают", match.Matched, match.Total)))
	} else {
		lines = append(lines, mutedStyle.Render("не активен"))
	}
	lines = append(lines, "")

	for _, key := range profile.EnvKeys {
		value := p.Models[key]
		lines = append(lines, mutedStyle.Render(truncate(profile.EnvLabels[key], width)))
		if value == "" {
			lines = append(lines, errorStyle.Render("  <не задано>"))
		} else {
			lines = append(lines, "  "+truncate(value, width-2))
			if label, ok := m.modelLabel(value, p.Provider); ok {
				lines = append(lines, "  "+mutedStyle.Render(truncate(label, width-2)))
			} else if !isAlias(value) && p.Provider == m.modelsFor {
				lines = append(lines, "  "+warnStyle.Render("нет в каталоге моделей"))
			}
		}
		lines = append(lines, "")
	}

	lines = append(lines,
		mutedStyle.Render("Файл: "+truncate(m.svc.Profiles.PathFor(p.Name), width-6)),
	)
	if m.fromCache {
		lines = append(lines, mutedStyle.Render("Каталог моделей: кэш"))
	}
	return padLines(lines, width, height)
}

func (m *model) editorLines() []string {
	if m.edit == nil {
		return []string{errorStyle.Render("Внутренняя ошибка: профиль не загружен")}
	}

	lines := []string{titleStyle.Render("Редактор профиля"), ""}

	nameLabel := "  Имя"
	if m.editCursor == 0 {
		nameLabel = "› Имя"
	}
	lines = append(lines, mutedStyle.Render(nameLabel))
	lines = append(lines, "  "+m.nameInput.View())
	lines = append(lines, "")

	providerLabel := "  Провайдер"
	if m.editCursor == 1 {
		providerLabel = "› Провайдер"
	}
	lines = append(lines, mutedStyle.Render(providerLabel))
	lines = append(lines, "    "+truncate(m.edit.Provider+" · "+m.svc.ProviderLabel(m.edit.Provider), m.width-8))
	lines = append(lines, mutedStyle.Render("    ←/→ сменить провайдера"))
	lines = append(lines, "")

	baseLabel := "  Base URL"
	if m.editCursor == 2 {
		baseLabel = "› Base URL"
	}
	lines = append(lines, mutedStyle.Render(baseLabel))
	lines = append(lines, "  "+m.baseURLInput.View())
	lines = append(lines, mutedStyle.Render("    пусто — использовать адрес провайдера"))
	lines = append(lines, "")

	for i, key := range profile.EnvKeys {
		field := i + 3
		marker := "  "
		if m.editCursor == field {
			marker = "› "
		}
		lines = append(lines, mutedStyle.Render(marker+profile.EnvLabels[key]))
		value := m.edit.Models[key]
		if value == "" {
			lines = append(lines, "    "+warnStyle.Render("<не задано — Enter для выбора>"))
		} else {
			lines = append(lines, "    "+truncate(value, m.width-8))
			if label, ok := m.modelLabel(value, m.edit.Provider); ok {
				lines = append(lines, "    "+mutedStyle.Render(truncate(label, m.width-8)))
			} else if !isAlias(value) && m.edit.Provider == m.modelsFor {
				lines = append(lines, "    "+warnStyle.Render("нет в каталоге"))
			}
		}
	}

	lines = append(lines, "", mutedStyle.Render("Токен берётся из провайдера; base URL можно переопределить выше."))
	return lines
}

func (m *model) pickerLines() []string {
	label := profile.EnvLabels[m.pickerKey]
	lines := []string{
		titleStyle.Render("Выбор модели"),
		mutedStyle.Render(label + " · " + m.svc.ProviderLabel(m.pickerProvider())),
		"",
	}
	lines = append(lines, "  "+m.pickerSearch.View(), "")

	if m.loading {
		lines = append(lines, mutedStyle.Render("Загружаю каталог моделей…"))
		return lines
	}
	if m.modelsErr != nil {
		lines = append(lines, warnStyle.Render("Не удалось обновить каталог:"))
		lines = append(lines, warnStyle.Render(truncate(m.modelsErr.Error(), m.width-8)))
		if errors.Is(m.modelsErr, provider.ErrNoToken) {
			lines = append(lines, mutedStyle.Render("Задайте токен: Esc, затем Esc и t (или aps token set)."), "")
		} else {
			lines = append(lines, mutedStyle.Render("Показаны данные из кэша. ctrl+r — повторить."), "")
		}
		if len(m.pickerFiltered) == 0 {
			return lines
		}
	}
	if len(m.pickerFiltered) == 0 {
		lines = append(lines, mutedStyle.Render("Ничего не найдено."))
		return lines
	}

	visible := m.pickerVisibleItems()
	start := m.pickerOffset
	end := start + visible
	if end > len(m.pickerFiltered) {
		end = len(m.pickerFiltered)
	}
	for i := start; i < end; i++ {
		item := m.pickerFiltered[i]
		line := item.Title
		if item.Current {
			line = "● " + line
		}
		if i == m.pickerCursor {
			lines = append(lines, selectedStyle.Render(fitPlain(line, m.width-4)))
		} else {
			lines = append(lines, fitPlain(line, m.width-4))
		}
		sub := item.Subtitle
		if item.Missing {
			sub = warnStyle.Render(sub)
		} else {
			sub = mutedStyle.Render(sub)
		}
		lines = append(lines, "  "+fitPlain(sub, m.width-8))
	}

	mode := "только chat + tools"
	if m.pickerAll {
		mode = "все chat-модели"
	}
	position := fmt.Sprintf("%d–%d из %d", start+1, end, len(m.pickerFiltered))
	lines = append(lines, "", mutedStyle.Render(fmt.Sprintf("%s · %s", position, mode)))
	return lines
}

func (m *model) settingsLines() []string {
	lines := []string{titleStyle.Render("Настройки"), ""}
	marker := "  "
	if m.settingsFocus == 0 {
		marker = "› "
	}
	lines = append(lines, mutedStyle.Render(marker+"Папка профилей (синхронизируется):"))
	lines = append(lines, "  "+m.profilesInput.View())
	lines = append(lines, "")
	marker = "  "
	if m.settingsFocus == 1 {
		marker = "› "
	}
	lines = append(lines, mutedStyle.Render(marker+"settings.json Claude Code:"))
	lines = append(lines, "  "+m.settingsInput.View())
	lines = append(lines, "")
	marker = "  "
	if m.settingsFocus == 2 {
		marker = "› "
	}
	lines = append(lines, mutedStyle.Render(marker+"Провайдер по умолчанию:"))
	lines = append(lines, "    "+truncate(m.svc.Cfg.DefaultProvider+" · "+m.svc.ProviderLabel(m.svc.Cfg.DefaultProvider), m.width-8))
	lines = append(lines, mutedStyle.Render("    ←/→ сменить"))
	lines = append(lines, "")
	lines = append(lines, mutedStyle.Render(truncate("Токен: "+m.tokenSourceLabel(m.svc.Cfg.DefaultProvider), m.width-8)))
	lines = append(lines, mutedStyle.Render(truncate("Конфиг: "+config.ConfigPath(), m.width-8)))
	lines = append(lines, mutedStyle.Render("Токены не хранятся в папке профилей."))
	return lines
}

func (m *model) tokenLines() []string {
	lines := []string{titleStyle.Render("API-токен"), ""}
	lines = append(lines, mutedStyle.Render("Провайдер: "+m.tokenProvider+" · "+m.svc.ProviderLabel(m.tokenProvider)))
	lines = append(lines, mutedStyle.Render("Сейчас: "+m.tokenSourceLabel(m.tokenProvider)))
	lines = append(lines, mutedStyle.Render("←/→ или p — сменить провайдера"))
	lines = append(lines, "")
	lines = append(lines, mutedStyle.Render("Вставьте новый токен (Shift+Insert / Ctrl+Shift+V):"))
	lines = append(lines, "  "+m.tokenInput.View())
	lines = append(lines, "")
	lines = append(lines, mutedStyle.Render("Если вставка не работает — выполните в другом терминале:"))
	lines = append(lines, mutedStyle.Render("  ./aps token set --provider "+m.tokenProvider))
	lines = append(lines, "")
	lines = append(lines, mutedStyle.Render("Токен хранится в системном keyring."))
	lines = append(lines, mutedStyle.Render(truncate("Если keyring недоступен — в "+config.CredentialsPath()+" с правами 0600.", m.width-8)))
	lines = append(lines, mutedStyle.Render("В папку профилей токен не попадает."))
	return lines
}

func (m *model) confirmApplyLines() []string {
	if m.pendingProfile == nil {
		return []string{errorStyle.Render("Нет профиля")}
	}
	lines := []string{
		titleStyle.Render("Применить профиль " + m.pendingProfile.Name + "?"),
		mutedStyle.Render("settings: " + m.svc.Cfg.SettingsPath),
		"",
	}
	if len(m.diff) == 0 {
		lines = append(lines, successStyle.Render("Настройки уже совпадают — изменений нет."))
	} else {
		for _, c := range m.diff {
			old := c.Old
			if old == "" {
				old = "<не задано>"
			}
			newValue := c.New
			if newValue == "" {
				newValue = "<не задано>"
			}
			if c.Sensitive {
				if old != "<не задано>" {
					old = secret.Mask(c.Old)
				}
				if newValue != "<не задано>" {
					newValue = secret.Mask(c.New)
				}
			}
			lines = append(lines, mutedStyle.Render(c.Key))
			lines = append(lines, "  "+warnStyle.Render(truncate(old, m.width-8)))
			lines = append(lines, "  "+successStyle.Render(truncate(newValue, m.width-8)))
			lines = append(lines, "")
		}
		lines = append(lines, mutedStyle.Render(truncate("Будет создан backup в "+m.svc.Settings.BackupDir(), m.width-8)))
	}
	return lines
}

func (m *model) confirmDeleteLines() []string {
	if m.pendingDelete == nil {
		return []string{errorStyle.Render("Нет профиля")}
	}
	return []string{
		titleStyle.Render("Удалить профиль " + m.pendingDelete.Name + "?"),
		"",
		mutedStyle.Render("Файл: " + m.svc.Profiles.PathFor(m.pendingDelete.Name)),
		"",
		warnStyle.Render("Это действие нельзя отменить."),
	}
}

func padLines(lines []string, width, height int) []string {
	out := make([]string, 0, height)
	for i := 0; i < height; i++ {
		if i < len(lines) {
			out = append(out, padLine(lines[i], width))
		} else {
			out = append(out, strings.Repeat(" ", max(0, width)))
		}
	}
	return out
}

func padLine(s string, width int) string {
	if width <= 0 {
		return ""
	}
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

func fitPlain(s string, width int) string {
	return padLine(truncate(s, width), width)
}

func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	return string(r[:width-1]) + "…"
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
