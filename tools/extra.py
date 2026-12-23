"""Вещи, которые продаются на аукционе, а в официальной базе их нет.

    python tools/extra.py ui

Дописывает их в ui/items.json. assets.py зовёт это сам. Появится вещь в базе, и
отсюда она больше не возьмётся: официальное важнее.

Номера нашли другие игроки, которые тоже пишут программы для аукциона. Часть есть
в обращениях к официальной базе (github.com/EXBO-Studio/stalcraft-database/issues,
номера 36 и 37), остальные в открытых списках oarer/sc-db и rtxvrr/stalzone-item-ids.
Берём только то, что нужно, а не весь список. Картинок нет, их Барыч снимает с экрана.

Подарков пять видов, так написано в патчноуте от 9 декабря 2026, а номера у них идут
подряд. Семь кейсов Ёлочки 2025-2026 сюда не берём: с декабря 2026 кейс один.
Его номера в списках не было. Номера кейсов идут подряд, и из следующих за последним
известным на аукционе продаётся только этот. Автор сверил цену с игрой: совпала.
"""
import json,sys

EXTRA=[
    ('1r91r','Кейс Ёлочки','X-Mas Tree Case','other','default'),
    ('nknq6','Скромный подарок','Modest Gift','other','default'),
    ('4k31p','Маленький подарок','Small Gift','other','default'),
    ('krzv0','Обычный подарок','Regular Gift','other','default'),
    ('q0ng6','Большой подарок','Big Gift','other','default'),
    ('j0gv7','Огромный подарок','Huge Gift','other','default'),
    ('5539g','Оружейный кейс','Weapons Case','other','default'),
    ('z3o52','Боевой набор','Battle Pack','other','default'),
    ('n4kw9','Ящик «Рыб»','','other','default'),
    ('rg1z','Контейнер «Фарадей»','','bags','master'),
    ('dm6l2','Протоартефакт','Protoartifact','art','default'),
    ('y4gr3','Крупный артефактный фрагмент','Large Artifact Fragment','misc','default'),
    ('3gq6k','Набор компонентов оружия (Мастер)','Pack of Weapon Components (Master)','misc','default'),
    ('2o0qm','Набор компонентов оружия (Ветеран)','Pack of Weapon Components (Veteran)','misc','default'),
    ('dmyg9','Набор компонентов оружия (Сталкер)','Pack of Weapon Components (Stalker)','misc','default'),
    ('96znw','Набор компонентов брони (Ветеран)','Pack of Armor Components (Veteran)','misc','default'),
    ('0rl4r','Компонент оружия (Мастер)','Weapon Component (Master)','misc','default'),
    ('rwvnl','Компонент оружия (Ветеран)','Weapon Component (Veteran)','misc','default'),
    ('lyr7q','Компонент оружия (Сталкер)','Weapon Component (Stalker)','misc','default'),
    ('p6qm5','Компонент брони (Мастер)','Armor Component (Master)','misc','default'),
    ('n4wrw','Компонент брони (Ветеран)','Armor Component (Veteran)','misc','default'),
    ('okp04','Компонент брони (Сталкер)','Armor Component (Stalker)','misc','default'),
    ('zzwl2','Инъектор','Injector','misc','default'),
    ('y4g93','Фильтр','Filter','misc','default'),
    ('g41qg','Ящик патронов 9x39 СБП','Crate of 9x39 mm SBP Rounds','ammo','default'),
    ('1rlzq','Ящик патронов 7.62 мм СБП','Crate of 7.62 mm SBP Rounds','ammo','default'),
    ('96zlw','Ящик патронов 5.56 мм СБП','Crate of 5.56 mm SBP Rounds','ammo','default'),
]

def add(items):
    ids={i['id'].lower() for i in items}; names={i['n'] for i in items}
    new=[{'id':id,'n':n,'e':e,'c':c,'r':r,'i':''} for id,n,e,c,r in EXTRA if id.lower() not in ids and n not in names]
    return items+new,len(new)

if __name__=='__main__':
    path=sys.argv[1]+'/items.json'
    items,n=add(json.load(open(path,encoding='utf-8')))
    json.dump(items,open(path,'w',encoding='utf-8',newline=''),ensure_ascii=False,separators=(',',':'))
    print('дописал',n,'всего',len(items))
