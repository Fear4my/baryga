package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Настройки и кошельки лежат в папке пользователя, а не рядом с программой,
// поэтому саму программу можно спокойно отдать другу: ключей в ней нет.

type Fav struct {
	ID    string `json:"id"`
	Q     int    `json:"q"`     // нужное качество артефакта, -1 любое
	P     int    `json:"p"`     // нужная заточка, -1 любая
	Below int64  `json:"below"` // сообщить, если дешевле, за штуку
	Above int64  `json:"above"` // сообщить, если берут дороже, за штуку
}

// UnmarshalJSON нужен для старых настроек: заточки в них ещё не было.
func (f *Fav) UnmarshalJSON(b []byte) error {
	type plain Fav
	x := plain{Q: -1, P: -1}
	err := json.Unmarshal(b, &x)
	*f = Fav(x)
	return err
}

// fits говорит, та ли это вещь, за которой следят.
func (f Fav) fits(v Variant) bool {
	return (f.Q < 0 || int(v.Q) == f.Q) && (f.P < 0 || int(v.P) == f.P)
}

type Purchase struct {
	N        int64   `json:"n"`
	ID       string  `json:"id"`
	Q        int     `json:"q"`
	P        int     `json:"p"`
	Bonus    string  `json:"bonus"`
	Name     string  `json:"name,omitempty"` // своё имя вещи, как у Deal
	Amount   int     `json:"amount"`
	Buy      int64   `json:"buy"`
	Target   int64   `json:"target"` // за сколько советовали выставить, за весь лот
	Bought   int64   `json:"bought"`
	Sold     int64   `json:"sold"`
	SoldAt   int64   `json:"soldAt"`
	Net      int64   `json:"net"` // сколько пришло после комиссии
	Fee      float64 `json:"fee"`
	DealKey  string  `json:"dealKey"`
	FromCash bool    `json:"fromCash"`
	To       int     `json:"to"`    // до скольки заточит перед продажей, 0 если продаст как есть
	Extra    int64   `json:"extra"` // сколько уйдёт на заточку
	Goal     int64   `json:"goal"`  // цена за весь лот, о которой просил сказать; 0 значит «реши сам»
	Told     int64   `json:"told"`  // о какой цене уже сказали

	NoCost bool  `json:"noCost"` // за сколько куплено, неизвестно: вещь увидели в «Моих лотах»
	List   int64 `json:"list"`   // за сколько стоит на аукционе, 0 если не выставлено
	ListAt int64 `json:"listAt"` // когда заметили, что выставлено
	Ends   int64 `json:"ends"`   // когда лот вернётся
	Exact  bool  `json:"exact"`  // лот нашёлся на аукционе, время точное
	Live   int64 `json:"live"`   // когда последний раз видели его на аукционе
	Gone   int64 `json:"gone"`   // когда заметили, что пропал
	Near   bool  `json:"near"`   // время с экрана уже поправлено на часы аукциона
	Bid    int64 `json:"bid"`    // какая ставка на нём была
	Auto   bool  `json:"auto"`   // продажу Барыч увидел сам
	Cashed bool  `json:"cashed"` // деньги за неё прибавлены к балансу
	Mail   int64 `json:"mail"`   // столько за неё лежит на почте в игре, пока не заберут
	Unsure int64 `json:"unsure"` // лот за эту цену пропал, а купили его или нет, непонятно

	// Twins это чужие лоты, точь-в-точь как твой: когда они кончаются. А когда твой
	// пропал, тут остаются только те, что пропали вместе с ним.
	Twins []int64 `json:"twins,omitempty"`

	Pic string `json:"pic,omitempty"` // картинка с экрана, если вещи ещё нет в базе
}

// threshold это цена за весь лот, на которой пора дать знать: своя, если её
// задали, иначе на 10% выше той, на которую рассчитывали при покупке.
// Если уже говорили, повторяем, только когда выросло ещё на 10%.
func (p *Purchase) threshold() int64 {
	switch {
	case p.Told > 0:
		return p.Told + p.Told/10
	case p.Goal > 0:
		return p.Goal
	}
	base := max(p.Target, p.List)
	return base + base/10
}

type Point struct {
	T int64 `json:"t"`
	V int64 `json:"v"`
}

type Wallet struct {
	Known     bool       `json:"known"`
	Balance   int64      `json:"balance"`
	Purchases []Purchase `json:"purchases"`
	Capital   []Point    `json:"capital"` // деньги плюс купленный товар
	Took      int64      `json:"took"`    // сколько забрали с почты в последний раз
	TookAt    int64      `json:"tookAt"`  // и когда
	Next      int64      `json:"next"`
	Seen      int64      `json:"seen"` // когда баланс последний раз увидели на экране
}

func (w *Wallet) invested() (s int64) {
	for _, p := range w.Purchases {
		if p.SoldAt == 0 {
			s += p.Buy
		}
	}
	return
}

// mail считает, сколько денег за проданное ждёт на почте.
func (w *Wallet) mail() (s int64) {
	for _, p := range w.Purchases {
		s += p.Mail
	}
	return
}

// total это всё, что есть у человека: карман, почта и вложенное в товар.
func (w *Wallet) total() int64 { return w.Balance + w.mail() + w.invested() }

func (w *Wallet) earned() (s int64) {
	for _, p := range w.Purchases {
		if p.SoldAt != 0 && !p.NoCost { // не знаем, за сколько куплено, значит не знаем и прибыль
			s += p.Net - p.Buy
		}
	}
	return
}

// mark записывает точку на график капитала.
func (w *Wallet) mark() {
	if !w.Known {
		return
	}
	w.Capital = append(w.Capital, Point{time.Now().UnixMilli(), w.total()})
	if len(w.Capital) > 2000 {
		w.Capital = w.Capital[len(w.Capital)-2000:]
	}
}

type Config struct {
	Region      string           `json:"region"`
	ClientID    string           `json:"clientId"`
	Secret      string           `json:"secret"`
	Webhook     string           `json:"webhook"`
	DiscordOn   bool             `json:"discordOn"`
	MinPercent  float64          `json:"minPercent"`
	MinProfit   int64            `json:"minProfit"`
	Auto        bool             `json:"auto"`
	Either      bool             `json:"either"` // хватит одного из двух порогов
	Fee         float64          `json:"fee"`
	Reserve     float64          `json:"reserve"`
	Days        float64          `json:"days"`
	MinSales    int              `json:"minSales"`
	Off         []string         `json:"off"`        // выключенные категории
	GearRanks   []string         `json:"gearRanks"`  // какой редкости показывать снаряжение
	ArtRanks    []string         `json:"artRanks"`   // какой редкости показывать артефакты
	GrayOff     bool             `json:"grayOff"`    // обычные артефакты уже убрали, дальше решает человек
	ArtPercent  float64          `json:"artPercent"` // с какой прибыли показывать лоты в «Ликвиде»
	Banned      []string         `json:"banned"`     // предметы, которые больше не показывать
	Paint       string           `json:"paint"`
	Sound       bool             `json:"sound"`
	FatOn       bool             `json:"fatOn"`      // отдельно сообщать о жирных лотах
	FatPercent  float64          `json:"fatPercent"` // от скольких процентов лот жирный
	FatProfit   int64            `json:"fatProfit"`  // и от скольких рублей, 0 значит «под мой баланс»
	FatSound    string           `json:"fatSound"`
	Build       buildWish        `json:"build"`   // что просили во вкладке «Сборки»
	SharpOn     bool             `json:"sharpOn"` // искать артефакты под заточку
	SharpTo     int              `json:"sharpTo"`
	SharpCost   int64            `json:"sharpCost"` // во сколько обходится заточка одного
	FarmOn      bool             `json:"farmOn"`    // подсказывать, что сейчас выгодно фармить
	Farm        []string         `json:"farm"`
	FarmPercent float64          `json:"farmPercent"`
	StashOn     bool             `json:"stashOn"`  // подсказывать про тайники
	FarmHide    map[string]int64 `json:"farmHide"` // закрыто крестиком до этого времени
	Paused      bool             `json:"paused"`
	Background  bool             `json:"background"` // работать без открытой вкладки
	AppWindow   bool             `json:"appWindow"`  // открывать отдельным окном, а не вкладкой браузера
	Copy        bool             `json:"copy"`       // копировать имя при выборе лота
	Token       string           `json:"token"`      // пропуск для вкладки
	Overlay     bool             `json:"overlay"`    // окошко поверх игры и значок у часов
	OverlayKey  string           `json:"overlayKey"`
	OverlayX    int              `json:"overlayX"`
	OverlayY    int              `json:"overlayY"`
	OverlayZoom int              `json:"overlayZoom"` // размер окошка в процентах
	// OverlayMoved: человек сам передвинул окошко, ставим туда же
	OverlayMoved bool `json:"overlayMoved"`
	OverlayTop   bool `json:"overlayTop"` // окошко уже переставили наверх, дальше решает человек
	TrayTold     bool `json:"trayTold"`   // про значок у часов уже рассказали
	// ReadMoney: смотреть баланс на экране, когда открыт инвентарь
	ReadMoney bool               `json:"readMoney"`
	MoneyAt   [6]int             `json:"moneyAt"`   // где на мониторе строка с деньгами и какого он размера
	LotsAt    [6]int             `json:"lotsAt"`    // то же для списка «Мои лоты»
	Shift     int64              `json:"shift"`     // насколько часы компьютера расходятся с аукционом, в миллисекундах
	ShiftAt   int64              `json:"shiftAt"`   // и когда это узнали
	GameClass string             `json:"gameClass"` // по нему узнаём окно игры при следующем запуске
	Favs      []Fav              `json:"favs"`
	Wallets   map[string]*Wallet `json:"wallets"`
}

func defaultConfig() *Config {
	return &Config{Region: "RU", MinPercent: 10, ArtPercent: 10, MinProfit: 5000, Auto: true, Fee: 5, Reserve: 10,
		Days: 3, MinSales: 5, Paint: "green", Sound: true, FatOn: true, FatPercent: 30, FatSound: fatSounds[0],
		SharpOn: true, SharpTo: 15, FarmOn: true, StashOn: true, Farm: farmDefault(), FarmPercent: 10, DiscordOn: true, Copy: true, Overlay: true, OverlayKey: "Alt+B", OverlayZoom: 100, ReadMoney: true,
		GearRanks: []string{"veteran", "master", "legend"}, ArtRanks: slices.Clone(rankOrder[1:]), GrayOff: true, OverlayTop: true, Wallets: map[string]*Wallet{}}
}

func loadConfig(path string) *Config {
	c := defaultConfig()
	b, err := os.ReadFile(path)
	if err == nil {
		c.GrayOff, c.OverlayTop = false, false // в старых настройках этих записей нет
		if json.Unmarshal(b, c) != nil {
			// Файл испорчен: сохраняем его рядом и начинаем с чистого листа.
			os.Rename(path, path+".broken")
			c = defaultConfig()
		}
	}
	if c.Wallets == nil {
		c.Wallets = map[string]*Wallet{}
	}
	for _, w := range c.Wallets {
		for i := range w.Purchases {
			// Версия 1.20 видела эти деньги в кармане, но ждала, что скажет человек.
			if p := &w.Purchases[i]; p.Cashed && p.Mail > 0 {
				p.Cashed, p.Mail = false, 0
			}
		}
	}
	c.clamp()
	if !c.OverlayTop {
		// До 1.22 окошко было выше и стояло ниже, и на старом месте оно мешает. Один
		// раз ставим его наверх, а перетащить можно куда угодно.
		c.OverlayMoved, c.OverlayTop = false, true
	}
	if !c.GrayOff {
		// До 1.22 показывали и обычные артефакты, а их никто не носит. Убираем один
		// раз: кто вернёт их в настройках, у того они и останутся.
		c.ArtRanks, c.GrayOff = slices.DeleteFunc(c.ArtRanks, func(r string) bool { return r == rankOrder[0] }), true
	}
	return c
}

func clampF(v, lo, hi float64) float64 {
	if !(v >= lo) {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (c *Config) clamp() {
	c.MinPercent, c.ArtPercent = clampF(c.MinPercent, 1, 1000), clampF(c.ArtPercent, 1, 1000)
	c.Fee = clampF(c.Fee, 0, 50)
	c.Reserve = clampF(c.Reserve, 0, 90)
	c.Days = clampF(c.Days, 1, 14)
	c.MinSales = int(clampF(float64(c.MinSales), 3, 50))
	if c.MinProfit < 0 {
		c.MinProfit = 0
	}
	switch c.Region {
	case "RU", "EU", "NA", "SEA", "NEA":
	default:
		c.Region = "RU"
	}
	odd := func(r string) bool { return !slices.Contains(rankOrder, r) }
	c.GearRanks, c.ArtRanks = slices.DeleteFunc(c.GearRanks, odd), slices.DeleteFunc(c.ArtRanks, odd)
	c.FatPercent, c.FatProfit = clampF(c.FatPercent, 1, 1000), max(c.FatProfit, 0)
	if c.SharpTo != 5 && c.SharpTo != 10 {
		c.SharpTo = 15
	}
	c.Build.clamp()
	c.SharpCost, c.FarmPercent = min(max(c.SharpCost, 0), 1e12), clampF(c.FarmPercent, 1, 500)
	c.Farm = slices.DeleteFunc(c.Farm, func(id string) bool { return !slices.Contains(farmList, id) })
	if !slices.Contains(fatSounds, c.FatSound) {
		c.FatSound = fatSounds[0]
	}
	c.OverlayZoom = min(max(c.OverlayZoom, 60), 200)
	if !slices.Contains(overlayKeys, c.OverlayKey) {
		c.OverlayKey = overlayKeys[0]
	}
	switch c.Paint {
	case "green", "blue", "pink", "graphite", "black":
	default:
		c.Paint = "green"
	}
}

func saveConfig(path string, c *Config) error {
	b, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return err
	}
	os.MkdirAll(filepath.Dir(path), 0o700)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
