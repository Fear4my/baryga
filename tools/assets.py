# Собирает из базы игры компактный список предметов и иконки
import json,os,sys
from concurrent.futures import ThreadPoolExecutor
from PIL import Image
from extra import add
src,out=sys.argv[1],sys.argv[2]
L=json.load(open(f'{src}/ru/listing.json'))
SKIP={'PERSONAL_ON_GET','PERSONAL_DROP_ON_GET'}
CAT={'artefact':'art','weapon':'weapon','armor':'armor','attachment':'attach','weapon_modules':'attach','bullet':'ammo','grenade':'ammo','supply':'supply','medicine':'supply','containers':'bags','backpacks':'bags','device':'bags','misc':'misc','other':'other'}
items=[];jobs=[]
for x in L:
    if x['status']['state'] in SKIP or x['color']=='QUEST_ITEM': continue
    n=x['name']; name=(n.get('lines') or {}).get('ru') or n.get('text') or ''
    en=(n.get('lines') or {}).get('en') or ''
    if not name.strip(): continue
    p=x['data'].split('/'); id=p[-1][:-5]; ip=f'{src}/ru{x["icon"]}'
    has=os.path.exists(ip)
    # мебель для убежища и оружие арены почти наверняка не продаются, их проверяем последними
    odd='core.tooltip.hideout_furniture' in open(f'{src}/ru{x["data"]}').read() or name.strip().endswith('(А)')
    items.append({'id':id,'n':name.strip(),'e':en.strip(),'c':CAT[p[2]],'r':x['color'].replace('RANK_','').lower(),'i':x['icon'][7:-4] if has else '',**({'x':1} if odd else {})})
    if has: jobs.append((ip,f'{out}/icons/{id}.webp'))
def conv(j):
    im=Image.open(j[0]).convert('RGBA'); im.thumbnail((112,112),Image.LANCZOS); im.save(j[1],'WEBP',quality=78,method=4)
with ThreadPoolExecutor(2) as ex: list(ex.map(conv,jobs))
items,_=add(items) # чего нет в базе, а на аукционе есть
json.dump(items,open(f'{out}/items.json','w'),ensure_ascii=False,separators=(',',':'))
ids=[i['id'] for i in items]; low=[i.lower() for i in ids]
print(len(items),len(set(ids)),len(set(low)),'icons',len(jobs))
