package main

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"

	"golang.org/x/image/draw"
)

func bagText(things []bagThing) string {
	var out []string
	for _, t := range things {
		names := []string{}
		for _, id := range t.IDs {
			names = append(names, nameOf(id))
		}
		if len(names) == 0 {
			names = []string{"?"}
			if t.Pic == "" {
				names = []string{"? без картинки"}
			}
		}
		out = append(out, fmt.Sprintf("%s %s x%d", strings.Join(names, "|"), rankOrder[t.Rank], t.Amount))
	}
	return strings.Join(out, "\n")
}

// Настоящий кусок инвентаря. Белые шары это протоартефакты, их в официальной
// базе ещё нет, поэтому Барыч должен честно сказать, что не узнал их.
const bagWant = `? default x9
? newbie x2
? stalker x3
Аномальная пыль stalker x138
Янтарная полынь legend x18
Цветущий рыжий папоротник master x8
Пси-маячок master x2
Портативный квантовый генератор master x1`

func TestBag(t *testing.T) {
	img := openPicture(t, "testdata/bag1.png")
	// Тот же кусок так, как он выглядел бы на экране побольше и поменьше.
	for _, k := range []float64{1, 1.1111, 1.3333, 1.5, 2, .8333} {
		t.Run(fmt.Sprint(k), func(t *testing.T) {
			t.Parallel()
			pic := img
			if k != 1 {
				pic = resize(img, img.Rect, int(float64(img.Rect.Dx())*k+.5), int(float64(img.Rect.Dy())*k+.5))
			}
			for _, hint := range []float64{0, k} {
				things, ok := readBag(pic, pic.Rect, hint)
				if got := bagText(things); !ok || got != bagWant {
					t.Errorf("размер %v, подсказка %v, сетка %v, вышло:\n%s", k, hint, ok, got)
				}
			}
		})
	}
}

// TestBagPart: обвели только часть, остальное не нужно.
func TestBagPart(t *testing.T) {
	img := openPicture(t, "testdata/bag1.png")
	things, ok := readBag(img, image.Rect(225, 25, 365, 95), 1)
	if got := bagText(things); !ok || got != "Аномальная пыль stalker x138\nЯнтарная полынь legend x18" {
		t.Error(ok, got)
	}
	if things, _ := readBag(img, image.Rect(225, 110, 365, 320), 1); len(things) != 0 {
		t.Error("в пустых клетках что-то нашлось:", bagText(things))
	}
}

// TestBagOnScreen: вокруг обведённого всегда попадает кусок остального экрана,
// и сбивать с толку он не должен.
func TestBagOnScreen(t *testing.T) {
	screen := image.NewRGBA(image.Rect(0, 0, 700, 640))
	for i := range screen.Pix {
		screen.Pix[i] = uint8(30 + i*7919%61)
	}
	bag, at := openPicture(t, "testdata/bag1.png"), image.Pt(150, 150)
	draw.Draw(screen, bag.Rect.Add(at), bag, image.Point{}, draw.Src)
	for want, sel := range map[string]image.Rectangle{
		"Аномальная пыль stalker x138":                              image.Rect(222, 22, 295, 97),
		"Цветущий рыжий папоротник master x8\nПси-маячок master x2": image.Rect(0, 98, 147, 173),
		"Портативный квантовый генератор master x1":                 image.Rect(-4, 170, 150, 326),
	} {
		only := sel.Add(at)
		area := only.Inset(-80).Intersect(screen.Rect)
		pic := image.NewRGBA(image.Rect(0, 0, area.Dx(), area.Dy()))
		draw.Draw(pic, pic.Rect, screen, area.Min, draw.Src)
		if things, ok := readBag(pic, only.Sub(area.Min), 1); !ok || bagText(things) != want {
			t.Errorf("обвели %v, вышло:\n%s", sel, bagText(things))
		}
	}
}

// TestBagNothing: на картинке без инвентаря выдумывать вещи нельзя.
func TestBagNothing(t *testing.T) {
	plain := image.NewRGBA(image.Rect(0, 0, 400, 300))
	draw.Draw(plain, plain.Rect, image.NewUniform(color.RGBA{40, 44, 48, 255}), image.Point{}, draw.Src)
	if things, ok := readBag(plain, plain.Rect, 0); ok || len(things) != 0 {
		t.Error("на пустой картинке", ok, bagText(things))
	}
	lots := openPicture(t, "testdata/lots.png")
	if things, _ := readBag(lots, lots.Rect, 0); len(things) != 0 {
		t.Error("в списке лотов", bagText(things))
	}
}
