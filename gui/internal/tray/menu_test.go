package tray

import (
	"strings"
	"testing"
)

// shown is an item as the user sees it in the menu: label, then marks for state.
func shown(it Item) string {
	var b strings.Builder
	b.WriteString(it.Label)
	if !it.Enabled {
		b.WriteString(" [off]")
	}
	if it.Checked {
		b.WriteString(" [x]")
	}
	return b.String()
}

func find(t *testing.T, items []Item, id ItemID) Item {
	t.Helper()
	for _, it := range items {
		if it.ID == id {
			return it
		}
		for _, sub := range it.Items {
			if sub.ID == id {
				return sub
			}
		}
	}
	t.Fatalf("no item %q in %v", id, items)
	return Item{}
}

func TestTrayMenuItems(t *testing.T) {
	tests := []struct {
		name  string
		state State
		want  map[ItemID]string
	}{
		{
			name:  "serve running",
			state: State{Found: true, Running: true, Port: 4000, Theme: ThemeSystem},
			want: map[ItemID]string{
				ItemGateway:     "llmhub · шлюз [x]",
				ItemStatus:      "Работает · 127.0.0.1:4000 [off]",
				ItemCopyAddress: "Скопировать адрес API",
				ItemOpenWindow:  "Открыть LLM Hub",
				ItemOpenBrowser: "Открыть в браузере",
				ItemThemeSystem: "Как в системе [x]",
				ItemThemeDark:   "Тёмная",
				ItemQuit:        "Завершить",
			},
		},
		{
			name:  "serve on another port",
			state: State{Found: true, Running: true, Port: 4123},
			want:  map[ItemID]string{ItemStatus: "Работает · 127.0.0.1:4123 [off]"},
		},
		{
			name:  "serve stopped",
			state: State{Found: true, Theme: ThemeDark},
			want: map[ItemID]string{
				ItemGateway:     "llmhub · шлюз",
				ItemStatus:      "Остановлен [off]",
				ItemCopyAddress: "Скопировать адрес API [off]",
				ItemOpenWindow:  "Открыть LLM Hub",
				ItemThemeSystem: "Как в системе",
				ItemThemeDark:   "Тёмная [x]",
			},
		},
		{
			name:  "starting",
			state: State{Found: true, Switching: true},
			want: map[ItemID]string{
				ItemGateway:     "llmhub · шлюз [off]",
				ItemStatus:      "Запускается… [off]",
				ItemCopyAddress: "Скопировать адрес API [off]",
			},
		},
		{
			name:  "stopping",
			state: State{Found: true, Running: true, Port: 4000, Switching: true},
			want: map[ItemID]string{
				ItemGateway: "llmhub · шлюз [off] [x]",
				ItemStatus:  "Останавливается… [off]",
			},
		},
		{
			name:  "start failed",
			state: State{Found: true, Failed: true},
			want: map[ItemID]string{
				ItemGateway: "llmhub · шлюз",
				ItemStatus:  "Не удалось запустить [off]",
			},
		},
		{
			name:  "llmhub not installed",
			state: State{},
			want: map[ItemID]string{
				ItemGateway:     "llmhub · шлюз [off]",
				ItemStatus:      "llmhub не найден [off]",
				ItemCopyAddress: "Скопировать адрес API [off]",
				ItemOpenWindow:  "Открыть LLM Hub",
				ItemOpenBrowser: "Открыть в браузере",
				ItemQuit:        "Завершить",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items := Items(tt.state)
			for id, want := range tt.want {
				if got := shown(find(t, items, id)); got != want {
					t.Errorf("%s: got %q, want %q", id, got, want)
				}
			}
		})
	}
}

// The order of figure 16: the gateway first, quitting last.
func TestTrayMenuOrder(t *testing.T) {
	var got []string
	for _, it := range Items(State{Found: true, Running: true, Port: 4000}) {
		if it.Kind == Separator {
			got = append(got, "—")
			continue
		}
		got = append(got, it.Label)
	}
	want := "llmhub · шлюз|Работает · 127.0.0.1:4000|—|Скопировать адрес API|—|Открыть LLM Hub|Открыть в браузере|—|Тема|—|Завершить"
	if strings.Join(got, "|") != want {
		t.Fatalf("got  %s\nwant %s", strings.Join(got, "|"), want)
	}
}
