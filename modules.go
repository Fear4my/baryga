package main

import (
	"sort"
	"strings"
)

// Аномальные модули для оружия. На аукционе у них один общий номер, а в игре
// имя складывается из трёх слов: «Горизонтальный Люфтящий Декомпрессор». Первое
// слово улучшает оружие, второе ухудшает, третье меняет его сильнее всего. От
// третьего слова и качества цена отличается в десятки раз.
const moduleID = "1pyq"

// Аукцион присылает не слова, а их обозначения: definitionId в attributes.
var moduleWords = map[string]string{
	"ergonomics_pre": "Комфортный", "draw_time_pre": "Мгновенный", "aiming_speed_modifier_pre": "Фокусный",
	"equipped_speed_modifier_pre": "Подвижный", "aim_switch_time_pre": "Бдительный", "recoil_pre": "Вертикальный",
	"horizontal_recoil_pre": "Горизонтальный", "shoot_factor_decrement_pre": "Стабильный", "wiggle_pre": "Гармоничный",
	"hip_spread_pre": "Устойчивый", "recoil_gain_pre": "Плавный", "spread_pre": "Суммирующий",

	"ergonomics_suf": "Дискомфортный", "draw_time_suf": "Инертный", "aiming_speed_modifier_suf": "Медлительный",
	"equipped_speed_modifier_suf": "Заторможенный", "aim_switch_time_suf": "Дрожащий", "recoil_suf": "Уходящий",
	"horizontal_recoil_suf": "Сдвигающий", "shoot_factor_decrement_suf": "Нестабильный", "wiggle_suf": "Люфтящий",
	"hip_spread_suf": "Неустойчивый", "recoil_gain_suf": "Резкий", "spread_suf": "Отрицающий",

	"inside": "Компрессор", "inside2": "Декомпрессор", "equalizer_op": "Палач", "surge": "Пробойник",
	"berserk": "Агрессор", "concentration": "Губитель", "sadist": "Охотник", "sledgehammer": "Перфоратор",
	"marksman": "Снайпер", "gyroscope": "Регулятор", "acceleration": "Термос", "finish": "Завершитель",
	"ergonomics_aff": "Биостабилизатор", "draw_time_aff": "Экстрактор", "aiming_speed_modifier_aff": "Оператор",
	"equipped_speed_modifier_aff": "Слайдер", "aim_switch_time_aff": "Стрелок", "recoil_aff": "Держатель",
	"horizontal_recoil_aff": "Фиксатор", "shoot_factor_decrement_aff": "Гаситель", "wiggle_aff": "Вариатор",
	"hip_spread_aff": "Проектор", "recoil_gain_aff": "Седатор", "spread_aff": "Контролер",
}

const modMark = "mod" // с этого начинается Bonus модуля: mod|первое|второе|третье

// graded это вещи, у которых цвет зависит от качества, а не от самого предмета.
func graded(id string) bool { return catOf(id) == "art" || id == moduleID || id == "9yow" }

// parseModule собирает части модуля по порядку: их тип 0, 1 и 2.
func parseModule(list []any) (string, bool) {
	type part struct {
		kind float64
		id   string
	}
	var all []part
	for _, x := range list {
		m, _ := x.(map[string]any)
		id, _ := m["definitionId"].(string)
		if id == "" || strings.Contains(id, "|") {
			return "", false
		}
		kind, _ := m["type"].(float64) // у первого слова типа нет, это ноль
		all = append(all, part{kind, id})
	}
	if len(all) != 3 {
		return "", false
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].kind < all[j].kind })
	return strings.Join([]string{modMark, all[0].id, all[1].id, all[2].id}, "|"), true
}

// module отдаёт обозначения трёх слов, если это модуль и слова известны.
func (b bonusID) module() (p [3]string, ok bool) {
	if b == 0 {
		return
	}
	s := strings.Split(b.String(), "|")
	if len(s) != 4 || s[0] != modMark {
		return
	}
	return [3]string{s[1], s[2], s[3]}, true
}

// moduleName это имя модуля, как в игре. Появится новое слово, которого мы не
// знаем, и имя будет пустым: лучше общее «Оружейный модуль», чем неверное.
func (b bonusID) moduleName() string {
	p, ok := b.module()
	if !ok {
		return ""
	}
	var out []string
	for _, id := range p {
		w := moduleWords[id]
		if w == "" {
			return ""
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

// like говорит, что по цене v можно судить об o. Обычно это точно такая же вещь.
// А двух одинаковых модулей почти не бывает, поэтому сравниваем качество и третье слово.
func (v Variant) like(o Variant) bool {
	if v == o {
		return true
	}
	if v.Q != o.Q || v.P != o.P {
		return false
	}
	c := v.Bonus.concept()
	return c != 0 && c == o.Bonus.concept()
}

// moduleOf узнаёт модуль по имени, прочитанному с экрана. Одно слово мог
// закрыть курсор или обрезать край, поэтому хватает двух из трёх.
func moduleOf(name string) bool {
	n := 0
	for _, w := range strings.Fields(name) {
		w = strings.ToLower(strings.Trim(w, "«»\"."))
		for _, k := range moduleWords {
			if strings.ToLower(k) == w {
				n++
				break
			}
		}
	}
	return n >= 2
}
