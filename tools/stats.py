# Собирает из базы игры статы артефактов, контейнеров, брони и аптечек для вкладки «Сборки».
# Запуск: python tools/stats.py <папка с базой> ui
# Раздел extra база не знает: это три свойства, которые открываются на +5, +10 и +15.
# Их названия взяты из лотов аукциона, поэтому старые просто остаются как были.
import glob,json,os,sys
src,out=sys.argv[1],sys.argv[2]
FACTOR='stalker.artefact_properties.factor.'
HARM=('radiation','thermal','biological','psycho','frost') # заражения: копятся и вредят
WORN=('bullet_dmg_factor','health_bonus','speed_modifier','sprint_speed_modifier','regeneration_bonus','heal_efficiency','artefakt_heal') # что важно у брони
LESS={'bleeding_accumulation','combustion_accumulation','recoil_bonus','wiggle_bonus'} # тут минус это хорошо

NAMES={}

def read(path):
    d=json.load(open(path,encoding='utf-8')); stats,bag={},{}
    for b in d['infoBlocks']:
        for e in b.get('elements',[]):
            key=(e.get('name') or {}).get('key') or ''
            if key.startswith(FACTOR) and e['type'] in('range','numeric') and key[len(FACTOR):] not in stats: # дальше идёт прибавка от заточки
                lo,hi=(e['min'],e['max']) if e['type']=='range' else (e['value'],)*2
                k=key[len(FACTOR):]; stats[k]=hi if abs(hi)>=abs(lo) else lo
                text=str(((e.get('formatted') or {}).get('value') or {}).get('ru',''))
                NAMES.setdefault(k,[e['name']['lines']['ru'],'%' if '%' in text else ''])
            elif 'tooltip.backpack.' in key and e['type']=='numeric': bag[key.split('.')[-1]]=e['value']
    return d,stats,bag

def good(key,v):
    kind,_,rest=key.partition('_')
    return v<0 if (rest=='accumulation' and kind in HARM) or key in LESS else v>0

r=lambda x: round(x,3)
db={'art':{},'bag':{},'armor':{},'kit':{},'extra':json.load(open(f'{out}/stats.json',encoding='utf-8'))['extra']}
for p in sorted(glob.glob(f'{src}/ru/items/artefact/*/*.json')):
    id=os.path.basename(p)[:-5]; _,s,_=read(p); _,top,_=read(f'{os.path.dirname(p)}/_variants/{id}/15.json')
    for k,v in s.items(): # правило «полезное растёт на 2% за уровень, вредное не растёт» проверяем на каждом
        want=1.3 if good(k,v) else 1
        assert abs(top[k]/v-want)<.01 or (k=='recoil_bonus' and v>0),(id,k,v,top[k])
    if s: db['art'][id]={k:r(v) for k,v in s.items()}
for p in sorted(glob.glob(f'{src}/ru/items/containers/*.json')+glob.glob(f'{src}/ru/items/backpacks/*.json')):
    _,s,b=read(p); db['bag'][os.path.basename(p)[:-5]]={'n':int(b['size']),'eff':r(b['effectiveness']),'prot':r(b['inner_protection']),'own':{k:r(v) for k,v in s.items()}}
for p in sorted(glob.glob(f'{src}/ru/items/armor/*/*.json')):
    if p.replace('\\','/').split('/')[-2]=='device': continue
    id=os.path.basename(p)[:-5]; _,s,_=read(p); v=f'{os.path.dirname(p)}/_variants/{id}'
    bul=s.get('bullet_dmg_factor',0)
    up=[0]+[r(read(f'{v}/{n}.json')[1].get('bullet_dmg_factor',0)-bul) for n in(5,10,15)] if os.path.isdir(v) else []
    db['armor'][id]={'own':{k:r(x) for k,x in s.items() if k in WORN and x},'up':up}
# Аптечки: сколько лечат в секунду, сколько добавляют регенерации, сколько лечат сразу и сколько секунд действуют.
for p in sorted(glob.glob(f'{src}/ru/items/supply/**/*.json',recursive=True)):
    d=json.load(open(p,encoding='utf-8')); s={}
    for b in d['infoBlocks']:
        for e in b.get('elements',[]):
            name=((e.get('name') or e.get('key') or {}).get('lines') or {}).get('ru'); v=e.get('value')
            if name: s[name]=(v.get('lines') or {}).get('ru') if isinstance(v,dict) else v
    if s.get('Назначение')=='Лечение': db['kit'][os.path.basename(p)[:-5]]={'mend':r(s['Периодическое лечение']),'regen':r(s.get('Регенерация здоровья',0)),'now':r(s.get('Мгновенное лечение',0)),'time':int(s['Время действия'])}
assert '1r216' in db['kit'],'в базе нет аптечек, нужна папка ru/items/supply'
db['names']={k:NAMES[k] for k in sorted({k for s in db['art'].values() for k in s}|{k for b in db['bag'].values() for k in b['own']}|{k for v in db['extra'].values() for k in v if k in NAMES})}
json.dump(db,open(f'{out}/stats.json','w',encoding='utf-8',newline='\n'),ensure_ascii=False,separators=(',',':'))
print({k:len(v) for k,v in db.items()})
