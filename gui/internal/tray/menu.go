package tray

import "strconv"

// Theme of the window, as theme.ts of the page names it.
type Theme string

const (
	ThemeSystem Theme = "system"
	ThemeLight  Theme = "light"
	ThemeDark   Theme = "dark"
)

func validTheme(t Theme) bool { return t == ThemeSystem || t == ThemeLight || t == ThemeDark }

// State is everything the menu shows.
type State struct {
	Found     bool // llmhub is installed
	Running   bool
	Port      int
	Switching bool // the switch is starting or stopping serve
	Failed    bool // the last start from the menu failed
	Theme     Theme
}

type Kind int

const (
	Action Kind = iota
	Checkbox
	Radio
	Label // disabled text
	Separator
	Submenu
)

type ItemID string

const (
	ItemGateway     ItemID = "gateway"
	ItemStatus      ItemID = "status"
	ItemCopyAddress ItemID = "copy-address"
	ItemOpenWindow  ItemID = "open-window"
	ItemOpenBrowser ItemID = "open-browser"
	ItemTheme       ItemID = "theme"
	ItemThemeSystem ItemID = "theme-system"
	ItemThemeLight  ItemID = "theme-light"
	ItemThemeDark   ItemID = "theme-dark"
	ItemQuit        ItemID = "quit"
)

var themeItems = []struct {
	id    ItemID
	theme Theme
	label string
}{
	{ItemThemeSystem, ThemeSystem, "Как в системе"},
	{ItemThemeLight, ThemeLight, "Светлая"},
	{ItemThemeDark, ThemeDark, "Тёмная"},
}

// Item is a menu row, independent of Wails: tray.go draws it, tests read it.
type Item struct {
	ID          ItemID
	Kind        Kind
	Label       string
	Enabled     bool
	Checked     bool
	Accelerator string
	Items       []Item // of a Submenu
}

// Address is what other programs put in their OpenAI base URL. 127.0.0.1, not localhost:
// serve listens on IPv4 only, and localhost may resolve to ::1 first.
func Address(port int) string { return "http://127.0.0.1:" + strconv.Itoa(port) + "/v1" }

// Items is the menu of figure 16 for state s. Rows of the figure the app has no data for
// (models in memory, today's requests) and Settings (there is no such window) are left out.
func Items(s State) []Item {
	themes := make([]Item, 0, len(themeItems))
	for _, t := range themeItems {
		themes = append(themes, Item{ID: t.id, Kind: Radio, Label: t.label, Enabled: true, Checked: s.Theme == t.theme})
	}
	return []Item{
		{ID: ItemGateway, Kind: Checkbox, Label: "llmhub · шлюз", Enabled: s.Found && !s.Switching, Checked: s.Running},
		{ID: ItemStatus, Kind: Label, Label: status(s)},
		{Kind: Separator},
		{ID: ItemCopyAddress, Kind: Action, Label: "Скопировать адрес API", Enabled: s.Running && !s.Switching},
		{Kind: Separator},
		{ID: ItemOpenWindow, Kind: Action, Label: "Открыть LLM Hub", Enabled: true, Accelerator: "CmdOrCtrl+O"},
		{ID: ItemOpenBrowser, Kind: Action, Label: "Открыть в браузере", Enabled: true},
		{Kind: Separator},
		{ID: ItemTheme, Kind: Submenu, Label: "Тема", Enabled: true, Items: themes},
		{Kind: Separator},
		{ID: ItemQuit, Kind: Action, Label: "Завершить", Enabled: true, Accelerator: "CmdOrCtrl+Q"},
	}
}

func status(s State) string {
	switch {
	case !s.Found:
		return "llmhub не найден"
	case s.Switching && s.Running:
		return "Останавливается…"
	case s.Switching:
		return "Запускается…"
	case s.Running:
		return "Работает · 127.0.0.1:" + strconv.Itoa(s.Port)
	case s.Failed:
		return "Не удалось запустить"
	default:
		return "Остановлен"
	}
}

func themeOf(id ItemID) (Theme, bool) {
	for _, t := range themeItems {
		if t.id == id {
			return t.theme, true
		}
	}
	return "", false
}
