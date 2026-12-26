package main

import (
	_ "embed"
	"encoding/json"
	"math"
	"math/rand"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// Вкладка «Сборки»: какие артефакты положить в контейнер, чтобы на эти деньги
// вышло побольше скорости, живучести или того и другого, и ничего не вредило.
// Здесь правила и сам подбор, а лоты и цены в buildlots.go.
//
// Правила сверены с официальной базой и с настоящими сборками:
//   - полезное свойство = число из базы * проценты артефакта * (1 + 2% за каждый
//     уровень заточки) * эффективность контейнера;
//   - вредное от заточки и качества не растёт: внутри своего цвета оно идёт от 85%
//     до 100% числа из базы, поэтому 155% вредят чуть меньше, чем 160%. Проценты в
//     игре можно понизить, чтобы сборка влезла в пороги, и подбор этим пользуется;
//   - на +5, +10 и +15 открывается по дополнительному свойству, всего у артефакта их
//     три. Растут они так же, как основные. Какие уже открыты, аукцион пишет, а силу
//     не пишет, её считает extraBase;
//   - заражения складываются, контр-артефакты их вычитают, а контейнер пропускает
//     только часть. Наружу можно не больше 10 каждого, иначе пойдёт урон. Холод
//     контейнер не держит, его можно не больше 20.

//go:embed ui/stats.json
var statsRaw []byte

type bagStats struct {
	N    int                `json:"n"` // сколько в нём мест
	Eff  float64            `json:"eff"`
	Prot float64            `json:"prot"`
	Own  map[string]float64 `json:"own"`
}

type armorStats struct {
	Own map[string]float64 `json:"own"`
	Up  []float64          `json:"up"` // сколько пулестойкости добавляет заточка +0, +5, +10, +15
}

// kitStats это аптечка: пока она действует, лечит и добавляет регенерации.
type kitStats struct {
	Mend  float64 `json:"mend"` // процентов здоровья в секунду
	Regen float64 `json:"regen"`
	Now   float64 `json:"now"`  // столько лечит сразу
	Time  int     `json:"time"` // секунд
}

var stats = func() (s struct {
	Art   map[string]map[string]float64 `json:"art"`
	Bag   map[string]bagStats           `json:"bag"`
	Armor map[string]armorStats         `json:"armor"`
	Kit   map[string]kitStats           `json:"kit"`
	Names map[string][2]string          `json:"names"`
	Extra map[string][]string           `json:"extra"` // какие свойства открываются на +5, +10 и +15
}) {
	if err := json.Unmarshal(statsRaw, &s); err != nil {
		panic(err)
	}
	return
}()

const (
	dWalk = iota
	dRun  // то, что добавляется к ходьбе, когда бежишь
	dVit
	dBullet
	dRegen // регенерация
	dEff   // эффективность лечения
	dMend  // периодическое лечение
	dRad
	dTherm
	dBio
	dPsy
	dFrost
	dims
)

var statKeys = [dims]string{"speed_modifier", "sprint_speed_modifier", "health_bonus", "bullet_dmg_factor",
	"regeneration_bonus", "heal_efficiency", "artefakt_heal",
	"radiation_accumulation", "thermal_accumulation", "biological_accumulation", "psycho_accumulation", "frost_accumulation"}

const (
	sickOut   = 10.0 // столько каждого заражения можно выпустить наружу без вреда
	frostOut  = 20.0
	spare     = .2    // вплотную к порогу не подходим: игра округляет
	plainBody = 200.0 // пулестойкость, если броню не выбрали: примерно как у мастерской
	ownLevel  = 15    // до этого уровня точат сами
	worthLess = .8    // на столько слабее может быть сборка из +15, чтобы не брать +10
)

// tierLow это нижняя граница процентов у качества: 100 у необычного, 115 у особого.
func tierLow(q int) float64 { return 85 + 15*float64(q) }

// studied достаёт точные проценты изученного артефакта, в десятых. У неизученного 0.
func studied(v Variant, add map[string]any) int16 {
	r, ok := add["stats_random"].(float64)
	if !ok || v.Q < 0 {
		return 0
	}
	return int16(math.Round((tierLow(int(v.Q)) + 15*clampF((r+2)/4, 0, 1)) * 10))
}

func isSick(key string) bool { return slices.Contains(statKeys[dRad:], key) }

// helps говорит, полезное ли это свойство: заражение хорошо, когда его убавляют.
func helps(key string, v float64) bool {
	switch key {
	case "bleeding_accumulation", "combustion_accumulation", "recoil_bonus", "wiggle_bonus":
		return v < 0
	}
	return (v < 0) == isSick(key)
}

// artStat это свойство артефакта. Проценты неизученного неизвестны: тогда worst
// просит считать по худшему, чтобы сборка точно не вредила.
func artStat(key string, v float64, q, level, pct int, worst bool) float64 {
	lo := tierLow(q)
	have := float64(pct) / 10
	good := helps(key, v)
	if pct == 0 {
		switch have = lo + 7.5; {
		case worst && good:
			have = lo
		case worst:
			have = lo + 15
		}
	}
	if good {
		return v * have / 100 * (1 + .02*float64(level))
	}
	return v * (.85 + .15*clampF((have-lo)/15, 0, 1))
}

// extraKeys переводит названия свойств из лотов в те, что в базе игры.
func extraKeys(names string) (keys []string) {
	for _, s := range strings.Split(names, ",") {
		switch {
		case s == "" || strings.Contains(s, "|"):
			continue
		case s == "SPEED_MOD":
			s = "speed_modifier"
		case s == "STAMINA_REGENERATION":
			s = "stamina_regeneration_bonus"
		case strings.HasSuffix(s, "_ACC"):
			s = strings.ToLower(s) + "umulation"
		case strings.HasSuffix(s, "_DMG"):
			s = strings.ToLower(s) + "_factor"
		}
		keys = append(keys, strings.ToLower(s))
	}
	return
}

// usual это обычная сила каждого полезного свойства: три четверти артефактов дают
// его не больше, чем столько.
var usual = func() map[string]float64 {
	by, out := map[string][]float64{}, map[string]float64{}
	for _, art := range stats.Art {
		for key, v := range art {
			if helps(key, v) {
				by[key] = append(by[key], math.Abs(v))
			}
		}
	}
	for key, l := range by {
		slices.Sort(l)
		out[key] = l[(len(l)-1)*3/4]
	}
	return out
}()

// told это силы дополнительных свойств, которые разработчики сами назвали в
// патчноутах 2026 года: 14 января, 3 июня и 2 сентября. Там же видно, что правило
// про треть в extraBase верное.
var told = map[string]map[string]float64{
	"w4jo": {"regeneration_bonus": 1.8},  // Черная дыра
	"q10k": {"regeneration_bonus": 1.8},  // Звено
	"51l0": {"regeneration_bonus": 1.4},  // Харя
	"gyq5": {"heal_efficiency": 6.1},     // Спираль
	"y5yw": {"speed_modifier": .75},      // Гантель
	"kq4v": {"speed_modifier": 1.15},     // Темная калина
	"j3p6": {"artefakt_heal": .2},        // Смольник
	"qoq6": {"bleeding_protection": 3.9}, // Солнце
	"rn1z": {"stopping_protection": 6.5}, // Опал
}

// extraBase это сила дополнительного свойства до процентов и заточки. Если оно
// повторяет основное, то это треть основного, округлённая вверх: у Гелия основная
// скорость 1,1, дополнительная 0,4. Если такого у артефакта не было, точного числа
// не знаем и берём примерно, sure тогда false.
func extraBase(id, key string) (v float64, sure bool) {
	if v = told[id][key]; v != 0 {
		return v, true
	}
	if v = stats.Art[id][key]; v != 0 && helps(key, v) {
		if v /= 3; isSick(key) {
			return v, true
		}
		step := .1
		if math.Abs(v) < .3 {
			step = .05
		}
		return math.Copysign(math.Ceil(math.Abs(v)/step-1e-6)*step, v), true
	}
	if isSick(key) {
		return 0, false // на неизвестную защиту от заражения не надеемся
	}
	// То, ради чего собирают, считаем осторожно. Остальное чуть ниже обычного: так
	// выходит восстановление выносливости у Гелия, его основных свойств там нет.
	if v = usual[key] * .9; slices.Contains(statKeys[:], key) {
		v = usual[key] * 2 / 3
	}
	if !helps(key, v) {
		v = -v
	}
	return v, false
}

// part это один артефакт, который можно купить.
type part struct {
	id        string
	q, p, pct int
	level     int      // какой заточки он будет в сборке
	extra     []string // какие дополнительные свойства у него открыты
	price     int64
	end       int64
	low       int  // до скольких процентов понизить, тоже в десятых; 0, если не надо
	n         int  // номер лота: он один, хоть и понизить его можно по-разному
	lot       bool // настоящий лот; иначе цена по продажам, и таких можно взять несколько
	s         [dims]float64
	sum       [dims]float64 // что прибавит к сборке в этом контейнере
}

func (p *part) fill() {
	pct := p.pct
	if p.low > 0 {
		pct = p.low
	}
	p.s = [dims]float64{}
	for d, key := range statKeys {
		v := stats.Art[p.id][key]
		if v != 0 {
			p.s[d] = artStat(key, v, p.q, p.level, pct, d >= dRad)
		}
		if slices.Contains(p.extra, key) {
			v, _ = extraBase(p.id, key)
			p.s[d] += artStat(key, v, p.q, p.level, pct, d >= dRad)
		}
	}
}

// body это всё, что на человеке кроме артефактов.
type body struct {
	s     [dims]float64
	eff   float64
	prot  float64
	slots int
	kit   kitStats // с какой аптечкой ходит
}

func dress(bag bagStats, armor string, up int) body {
	b := body{eff: bag.Eff / 100, prot: bag.Prot / 100, slots: bag.N, kit: stats.Kit[stompID]}
	add := func(own map[string]float64) {
		for d, key := range statKeys {
			b.s[d] += own[key]
		}
	}
	add(bag.Own)
	if a, ok := stats.Armor[armor]; ok {
		add(a.Own)
		if i := up / 5; i < len(a.Up) {
			b.s[dBullet] += a.Up[i]
		}
	} else {
		b.s[dBullet] += plainBody
	}
	return b
}

// room это сколько заражения артефакты могут дать в сумме, чтобы вреда не было.
func (b *body) room(d int) float64 {
	if d == dFrost {
		return frostOut - b.s[d]
	}
	return (sickOut - b.s[d]) / (1 - b.prot)
}

// hp это приведённое здоровье, формула из игры: (100 + пулестойкость) * живучесть.
func hp(bullet, vit float64) float64 { return (100 + bullet) * (100 + vit) / 100 }

const (
	goalSpeed = "speed"
	goalFat   = "fat"
	goalCombo = "combo"
)

// healing это сколько процентов здоровья в секунду возвращается само: полпроцента у
// всех, ещё 0,2 за единицу регенерации и периодическое лечение, которое усиливает
// эффективность.
func healing(regen, eff, mend float64) float64 { return .5 + .2*regen + mend*(1+eff/100) }

// share это насколько хватает того, чего в сборке x: при x = half уже половина, а
// дальше каждая добавка даёт всё меньше. Поэтому сборка берёт всего понемногу, а не
// что-то одно.
func share(x, half float64) float64 {
	if x < 0 {
		return x / half
	}
	return x / (x + half)
}

const (
	stompID = "1r216" // аптечка «ТОПОТ», самая сильная. На неё считаем, если свою не выбрали
	bleed   = 30.0    // на столько режет эффективность первое же кровотечение, а его вешает почти любая пуля
)

// fights это сколько процентов в секунду лечит под огнём с нажатой аптечкой, когда уже
// идёт кровь. Регенерация, пока по тебе попадают, в пять раз слабее, а периодическое
// лечение работает как всегда: так написали сами разработчики.
func fights(s *[dims]float64, kit *kitStats) float64 {
	return .1 + .04*(s[dRegen]+kit.Regen) + (s[dMend]+kit.Mend)*max(1+(s[dEff]-bleed)/100, 0)
}

// revives это насколько сборка умеет лечиться, от 0 до 1. Люди смотрят, сколько лечит
// с аптечкой: тут решает эффективность, она усиливает и аптечку, и лечение брони. А без
// аптечки выручают регенерация и периодическое лечение. Нужно и то и другое, поэтому
// перемножаем: много одного не заменит другого. И хоть немного самой регенерации должно
// быть, даже если лечит что-то ещё: без неё сборку не носят.
func revives(base, b *body, sum *[dims]float64) float64 {
	s := b.s
	for d := range dRad {
		s[d] += sum[d]
	}
	calm := healing(s[dRegen], s[dEff], s[dMend]) - .5
	return max(.2+.8*share(fights(&s, &b.kit)-.9*fights(&base.s, &b.kit), 5), .05) * max(.5+.5*share(calm, 1), .05) * (.8 + .2*share(max(s[dRegen], 0), 3))
}

// worthOf это насколько сборка хороша для своей цели. Скорость это прежде всего
// ходьба: ради неё и собирают, чтобы трудно было попасть. Бег важен меньше. Жир это
// сколько пуль выдержишь, и желательно за счёт и живучести, и пулестойкости. Комбо это
// живучесть, лечение и чуть-чуть скорости: первые проценты решают, дальше важнее
// остальное. Лечение нужно всем, без него жирный тает так же, только дольше, но
// быстрому меньше, чем тому, кто стоит под пулями.
func worthOf(goal string, base, b *body, sum *[dims]float64) float64 {
	speed := b.s[dWalk] + sum[dWalk] + .25*(b.s[dRun]+sum[dRun])
	vit, bullet := b.s[dVit]+sum[dVit], b.s[dBullet]+sum[dBullet]
	fat := hp(bullet, vit)/hp(base.s[dBullet], base.s[dVit])*100 - 100
	heal, alive, armor := revives(base, b, sum), vit-base.s[dVit], share(bullet-base.s[dBullet], 40)
	switch goal {
	case goalSpeed:
		return max(speed, 0)*math.Pow(heal, .35) + min(speed, 0) + .02*fat
	case goalFat:
		fat += 20*share(alive, 10) + 10*armor
		return max(fat, 0)*heal + min(fat, 0)
	}
	if fat += 40*share(alive, 25) + 8*armor; speed <= 0 || fat <= 0 {
		return min(speed, fat, 0) + .02*max(speed, fat)
	}
	return fat*heal*share(speed, 6) + .02*(speed+fat)
}

// puzzle это задача подбора для одного контейнера.
type puzzle struct {
	goal   string
	base   body // человек без контейнера: от него считаем прибавку живучести
	b      body
	parts  []part
	byID   [][]int
	lots   int
	budget int64 // сколько осталось на артефакты
	unit   float64
}

// newPuzzle готовит список: убирает то, что не по деньгам, и то, что заведомо хуже
// другого такого же артефакта.
func newPuzzle(goal string, base, b body, all []part, budget int64) *puzzle {
	z := &puzzle{goal: goal, base: base, b: b, budget: budget}
	groups := map[string][]part{}
	var ids []string
	for _, p := range all {
		if p.price > budget || p.price <= 0 {
			continue
		}
		p.pack(b.eff)
		if groups[p.id] == nil {
			ids = append(ids, p.id)
		}
		groups[p.id] = append(groups[p.id], p)
	}
	slices.Sort(ids)
	empty := worthOf(goal, &base, &b, &[dims]float64{})
	for _, id := range ids {
		g := groups[id]
		slices.SortStableFunc(g, func(x, y part) int { return int(min(max(x.price-y.price, -1), 1)) })
		var kept []part
		for _, p := range g {
			better := 0
			for i := range kept {
				if kept[i].beats(&p) {
					if better++; !kept[i].lot {
						better = b.slots
					}
				}
			}
			if better < b.slots {
				kept = append(kept, p)
			}
		}
		var at []int
		for _, p := range kept {
			p.n = z.lots
			z.lots++
			z.unit = max(z.unit, worthOf(goal, &base, &b, &p.sum)-empty)
			for _, v := range p.lowered(b.eff) {
				at = append(at, len(z.parts))
				z.parts = append(z.parts, v)
			}
		}
		z.byID = append(z.byID, at)
	}
	z.unit = max(z.unit, .1)
	return z
}

// pack считает, что артефакт даст в контейнере с такой эффективностью.
func (p *part) pack(eff float64) {
	p.sum = p.s
	for d := range dRad {
		if p.sum[d] > 0 {
			p.sum[d] *= eff
		}
	}
}

// lowered это сам артефакт и он же с пониженными процентами, до нижней границы
// своего цвета. Понижать есть смысл только то, что вредит.
func (p part) lowered(eff float64) []part {
	out := []part{p}
	if p.pct == 0 || slices.Max(p.s[dRad:]) <= 0 {
		return out
	}
	for low := (p.pct - 1) / 10 * 10; low >= int(tierLow(p.q)*10); low -= 10 {
		v := p
		v.low = low
		v.fill()
		v.pack(eff)
		out = append(out, v)
	}
	return out
}

// beats говорит, что p не дороже o и ни в чём ему не уступает.
func (p *part) beats(o *part) bool {
	if p.price > o.price {
		return false
	}
	if p.q == o.q && p.level >= o.level && o.pct > 0 && p.pct >= o.pct &&
		!slices.ContainsFunc(o.extra, func(k string) bool { return !slices.Contains(p.extra, k) }) {
		return true // лишние проценты можно понизить
	}
	for d := range dims {
		if d < dRad && p.sum[d] < o.sum[d]-1e-9 || d >= dRad && p.sum[d] > o.sum[d]+1e-9 {
			return false
		}
	}
	return true
}

type tally struct {
	sum  [dims]float64
	cost int64
}

func (t *tally) add(p *part, sign float64) {
	for d := range t.sum {
		t.sum[d] += sign * p.sum[d]
	}
	t.cost += int64(sign) * p.price
}

// over это насколько сборка нарушает правила; 0 значит, что всё можно.
func (z *puzzle) over(t *tally) (bad float64) {
	for d := dRad; d < dims; d++ {
		if x := t.sum[d] - z.b.room(d) + spare; t.sum[d] > 1e-6 && x > 1e-6 {
			bad += .2 + x/25
		}
	}
	if t.cost > z.budget {
		bad += .2 + 4*float64(t.cost-z.budget)/float64(max(z.budget, 1))
	}
	return
}

// mark это общая оценка. Последние деньги тратим, только если от них есть толк.
func (z *puzzle) mark(t *tally) float64 {
	return worthOf(z.goal, &z.base, &z.b, &t.sum) - .1*z.unit*float64(t.cost)/float64(max(z.budget, 1)) - 2*z.unit*z.over(t)
}

// solve ищет сборку «отжигом»: меняет артефакты наугад, сначала смело, потом всё
// осторожнее. Перебрать всё нельзя: семь мест и сотни лотов это слишком много.
// С одним и тем же seed ответ всегда один и тот же.
func (z *puzzle) solve(seed int64, steps int) ([]int, float64) {
	n := z.b.slots
	now, used := make([]int, n), make([]bool, z.lots)
	for i := range now {
		now[i] = -1
	}
	var t tally
	score := z.mark(&t)
	best, top := []int(nil), math.Inf(-1)
	if z.over(&t) == 0 {
		best, top = slices.Clone(now), score
	}
	if len(z.parts) == 0 {
		return best, top
	}
	rnd := rand.New(rand.NewSource(seed))
	pick := func(old int) int {
		switch x := rnd.Intn(20); {
		case x == 0:
			return -1
		case x < 4: // ещё один такой же, как рядом: одинаковые ставить можно
			if j := now[rnd.Intn(n)]; j >= 0 {
				old = j
			}
			fallthrough
		case x < 10:
			if old >= 0 {
				for _, g := range z.byID {
					if g[0] <= old && old <= g[len(g)-1] {
						return g[rnd.Intn(len(g))]
					}
				}
			}
		}
		g := z.byID[rnd.Intn(len(z.byID))]
		return g[rnd.Intn(len(g))]
	}
	free := func(j, i, k int) bool { // лот один, второй раз его не купишь
		if j < 0 || !z.parts[j].lot || !used[z.parts[j].n] {
			return true
		}
		return z.same(j, now[i]) || (k >= 0 && z.same(j, now[k]))
	}
	for s := range steps {
		heat := z.unit * .6 * math.Pow(.004, float64(s)/float64(steps))
		i, k := rnd.Intn(n), -1
		if n > 1 && rnd.Intn(3) == 0 {
			if k = rnd.Intn(n - 1); k >= i {
				k++
			}
		}
		a, b := pick(now[i]), -1
		if !free(a, i, k) {
			continue
		}
		next := t
		if now[i] >= 0 {
			next.add(&z.parts[now[i]], -1)
		}
		if a >= 0 {
			next.add(&z.parts[a], 1)
		}
		if k >= 0 {
			if b = pick(now[k]); !free(b, k, i) || (z.same(a, b) && z.parts[b].lot) {
				continue
			}
			if now[k] >= 0 {
				next.add(&z.parts[now[k]], -1)
			}
			if b >= 0 {
				next.add(&z.parts[b], 1)
			}
		}
		m := z.mark(&next)
		if m < score && rnd.Float64() >= math.Exp((m-score)/heat) {
			continue
		}
		set := func(i, j int) {
			if now[i] >= 0 {
				used[z.parts[now[i]].n] = false
			}
			now[i] = j
		}
		set(i, a)
		if k >= 0 {
			set(k, b)
		}
		for _, j := range now {
			if j >= 0 {
				used[z.parts[j].n] = true
			}
		}
		t, score = next, m
		if score > top && z.over(&t) == 0 {
			best, top = append(best[:0:0], now...), score
		}
	}
	best = z.polish(best)
	return best, z.total(best)
}

// same говорит, что это один и тот же лот.
func (z *puzzle) same(i, j int) bool { return i >= 0 && j >= 0 && z.parts[i].n == z.parts[j].n }

func (z *puzzle) count(set []int) (t tally) {
	for _, j := range set {
		if j >= 0 {
			t.add(&z.parts[j], 1)
		}
	}
	return
}

func (z *puzzle) total(set []int) float64 {
	if set == nil {
		return math.Inf(-1)
	}
	t := z.count(set)
	return z.mark(&t)
}

// polish пробует заменить каждый артефакт на любой другой, пока становится лучше.
func (z *puzzle) polish(set []int) []int {
	if set == nil {
		return nil
	}
	set = slices.Clone(set)
	for again := true; again; {
		again = false
		for i, old := range set {
			rest := slices.Clone(set)
			rest[i] = -1
			t := z.count(rest)
			keep, top := old, z.total(set)
			for j := -1; j < len(z.parts); j++ {
				if j >= 0 && z.parts[j].lot && slices.ContainsFunc(rest, func(k int) bool { return z.same(j, k) }) {
					continue
				}
				next := t
				if j >= 0 {
					next.add(&z.parts[j], 1)
				}
				if m := z.mark(&next); m > top+1e-9 && z.over(&next) == 0 {
					keep, top = j, m
				}
			}
			if keep != old {
				set[i], again = keep, true
			}
		}
	}
	return set
}

// bagOffer это контейнер, который у человека уже есть (цена 0) или который можно купить.
type bagOffer struct {
	id    string
	price int64
	lot   bool
	end   int64
}

type answer struct {
	bag   bagOffer
	z     *puzzle
	set   []int
	score float64
}

// bestBuild перебирает контейнеры и для каждого подбирает артефакты. Сначала
// быстро, а лучшие три потом внимательнее.
func bestBuild(w *buildWish, bags []bagOffer, parts []part, budget int64, steps int) (win answer) {
	base := dress(bagStats{}, w.Armor, w.Up)
	var all []answer
	for _, o := range bags {
		if b, ok := stats.Bag[o.id]; ok && o.price <= budget {
			worn := dress(b, w.Armor, w.Up)
			if kit, ok := stats.Kit[w.Kit]; ok {
				worn.kit = kit
			}
			all = append(all, answer{bag: o, z: newPuzzle(w.Goal, base, worn, parts, budget-o.price), score: math.Inf(-1)})
		}
	}
	rounds := []struct{ keep, starts, steps int }{{len(all), 2, steps / 10}, {3, 6, steps}}
	if len(all) <= 3 {
		rounds = rounds[1:]
	}
	for _, r := range rounds {
		all = all[:min(len(all), r.keep)]
		type try struct{ i, seed int }
		jobs, mu, wg := make(chan try), sync.Mutex{}, sync.WaitGroup{}
		for range min(max(runtime.NumCPU()/2, 1), 4) { // остальное оставляем игре
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := range jobs {
					set, score := all[j.i].z.solve(int64(j.seed), r.steps)
					mu.Lock()
					if a := &all[j.i]; score > a.score || (score == a.score && slices.Compare(set, a.set) < 0) {
						a.set, a.score = set, score
					}
					mu.Unlock()
				}
			}()
		}
		for i := range all {
			for s := range r.starts {
				jobs <- try{i, s + 1}
			}
		}
		close(jobs)
		wg.Wait()
		slices.SortStableFunc(all, func(x, y answer) int {
			// Контейнер тоже стоит денег, и лишнего за него не платим.
			a, b := x.score-.1*x.z.unit*float64(x.bag.price)/float64(max(budget, 1)), y.score-.1*y.z.unit*float64(y.bag.price)/float64(max(budget, 1))
			switch {
			case a > b:
				return -1
			case a < b:
				return 1
			}
			return strings.Compare(x.bag.id, y.bag.id)
		})
	}
	if len(all) > 0 && all[0].set != nil {
		win = all[0]
	}
	return
}

// gain это сколько пользы от артефактов, если не смотреть на цену.
func (s *answer) gain() float64 {
	c := s.z.count(s.set)
	return worthOf(s.z.goal, &s.z.base, &s.z.b, &c.sum) - worthOf(s.z.goal, &s.z.base, &s.z.b, &[dims]float64{})
}

func (s *answer) holes() (n int) {
	for _, j := range s.set {
		if j < 0 {
			n++
		}
	}
	return
}

// levelBuild берёт в сборку только +15. Если на такую денег совсем мало, пробует от
// +10, потом от +5, потом любые. Послабление должно того стоить: ради пары лишних
// процентов пользы брать недоточенное никто не станет.
func levelBuild(w *buildWish, bags []bagOffer, parts []part, budget int64, steps int) (win answer) {
	last := -1
	for _, floor := range []int{15, 10, 5, 0} {
		var fit []part
		for _, p := range parts {
			if p.level >= floor {
				fit = append(fit, p)
			}
		}
		if len(fit) == last {
			continue
		}
		last = len(fit)
		s := bestBuild(w, bags, fit, budget, steps)
		if s.set == nil || s.holes() == len(s.set) && win.set != nil {
			continue
		}
		if win.set != nil && win.holes() < len(win.set) {
			// Не лучше или лучше совсем чуть-чуть. Но дальше смотрим: вдруг +5 спасёт.
			if had, now := win.gain(), s.gain(); had >= now || win.holes() <= s.holes() && had >= worthLess*now {
				continue
			}
		}
		win = s
	}
	return
}
