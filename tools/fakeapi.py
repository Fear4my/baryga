"""Поддельный аукцион в формате настоящего: чтобы проверять Барыча без ключа.

    python tools/fakeapi.py 9900
    baryga -data /tmp/проба -no-window -api http://127.0.0.1:9900

Ключ для него: Client ID 5555, Client Secret из сорока букв A.
/hits        сколько запросов пришло и сколько за последнюю минуту
/sell?i=0    продать лот номер 0 из списка MINE, это «мои лоты»; с &gone=1 просто снять его, без продажи
/bid?i=0&p=9 поставить на него ставку
/base        отсчитать сроки «моих лотов» от этой секунды
Слово long после порта: у предметов из LONG история за 420 дней, чтобы смотреть графики по месяцам
Слово deaf после порта: 50 секунд раздавать всем последнюю страницу, какую бы ни просили, как настоящий аукцион
"""
import json,random,sys,time,hashlib
from http.server import ThreadingHTTPServer,BaseHTTPRequestHandler
from urllib.parse import urlparse,parse_qs
from datetime import datetime,timedelta,timezone
iso=lambda t: datetime.fromtimestamp(t,timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')
hits=[]; START=time.time(); FARM=set(['9dk7y', 'y409k', '4k5dr', 'gn976', 'gn975', 'w3zj3', 'z30my', 'z3ogm', 'gnpr5', '4k3qo', 'y4y33', 'dr61j', '34zvl', 'gn956', 'z301y', '55621', '34z1l', '77oy6', 'y40kk', '4k5gr', 'q03mj', 'g0vn', 'z7lk', '5dgo', 'y7j0', '3gqkg', 'w3923', '03p1', 'klwv', 'z7pn', 'y7po', 'g0gp', 'wopo', '40vn', 'qvrk', 'jl66', 'll41', 'rr05', '03v1', 'qvwk', 'jl26', 'll11', 'rr45', 'm2g7', 'ov50', 'npz3', 'pry2', 'vrld', 'prl2', '7rp7', '6rpy', 'kl9v', '1d31', 'g02p', '5dp0', 'y7mo']); ARTS=set(['dm6l2', '9nd0', '1k96', 'gyn0', 'zy32', '5r5g', 'y54z', 'wg3p', '4lkp', 'kqr0', 'qo06', 'lj0j', 'gy10', 'zyw2', '5rog', 'y5nz', 'wglp', '4l7p', 'kqp0', 'qoq6', 'jkq7', 'ljrj', 'rnvg', '9n1w', '1k4q', 'gypg', 'zyo9', '5r34', 'y5yw', 'wgzd', 'gyjg', 'zyv9', '5r04', 'y5vw', 'wgvd', '4lml', 'kqj3', 'qo59', 'jkj4', 'ljpq', 'rnkl', '04yr', '9nml', '1kdg', 'gy06', 'zy7y', '5rd1', 'gyv6', 'zyly', '5rg1', 'y5jk', 'wg62', '4l1r', 'kqgy', 'qokj', '9nvy', '1kv2', 'gyg5', 'zypm', '5rpq', 'y5m3', 'wgr3', '4lpo', 'gyq5', 'zyrm', '5rwq', 'y5w3', 'wg53', 'gyln', 'zyqk', '5rzo', 'y5k0', 'wgwz', 'kqoj', 'qo94', 'jkml', 'ljn2', 'rn1z', '9n7z', '1kw1', 'gy7p', 'zymn', '5rm0', 'y5ro', 'wgko', '4lrn', 'kq4v', 'qodk', 'jky6', 'w4no', '49zn', 'k3yv', 'q1lk', 'j3p6', 'g34p', 'zjzn', '51l0', 'yq3o', 'w4jo', '7z77', '6goy', 'k3rv', 'q10k', 'j306'])
RE,HE,BI=['y7po', '5rd1', 'kqp0']
hms=lambda h,m,s:h*3600+m*60+s
MINE=[[RE,50000,50,hms(44,31,34),{}],[RE,50000,50,hms(44,31,40),{}],[RE,50000,50,hms(44,31,29),{}]]+[[HE,119999,1,hms(44,34,s),{'qlt':1,'bonus_properties':['a']}] for s in (34,40,51,60)]+[[BI,562000,1,hms(46,28,19),{'qlt':4}]]
MINE+=[[RE,50000,50,hms(44,31,52),{}],[RE,50000,50,hms(44,32,5),{}],[HE,119999,1,hms(44,36,0),{'qlt':1,'bonus_properties':['a']}],[BI,77000,1,hms(7,0,3),{'qlt':0}]] #BINT
BASE=[START]; SOLD=[]; BID={}; SHELF={}
UNIT={RE:900,HE:115000,BI:600000}
LONG={'g35n':(1900000,25),'dmjdn':(4000000,60),'1r91r':(48000,700)} if 'long' in sys.argv else {} # цена и продаж в день
RUN={'g35n':['2026-06-03'],'dmjdn':['2026-06-03','2026-12-02']} # когда лежал в кейсе: тогда он дешёвый, потом дорожает
def season(item,t):
    k=1.5
    for a in RUN.get(item,[]):
        d=(t-datetime.fromisoformat(a+'T00:00:00+00:00').timestamp())/86400
        if 0<=d<91: k=1.5-.75*min(d/12,1)
        elif 91<=d: k=min(.75+.75*(d-91)/60,1.5)
    return k
class H(BaseHTTPRequestHandler):
    protocol_version='HTTP/1.1'; keep=''
    def log_message(s,*a): pass
    def out(s,code,o,h={}):
        if s.keep and code==200: SHELF[s.keep]=(time.time(),o); h={'Cf-Cache-Status':'MISS'}
        s.keep=''
        b=json.dumps(o).encode(); s.send_response(code); s.send_header('Content-Type','application/json'); s.send_header('Content-Length',str(len(b)))
        for k,v in h.items(): s.send_header(k,v)
        s.end_headers(); s.wfile.write(b)
    def do_GET(s):
        u=urlparse(s.path); q=parse_qs(u.query)
        if u.path=='/hits': return s.out(200,{'hits':len(hits),'lastmin':sum(time.time()-h<60 for h in hits)})
        if u.path=='/base': BASE[0]=time.time(); return s.out(200,{})
        if u.path=='/sell':
            i=int(q['i'][0]); m=MINE.pop(i)
            if 'gone' not in q: SOLD.append((m,time.time()))
            return s.out(200,{'sold':m})
        if u.path=='/bid': BID[tuple(MINE[int(q['i'][0])][:4])]=int(q['p'][0]); return s.out(200,{})
        hits.append(time.time())
        if s.headers.get('Client-Id')!='5555' or s.headers.get('Client-Secret')!='A'*40: return s.out(401,{'title':'Unauthorized'})
        _,reg,_,item,what=u.path.split('/')
        if 'deaf' in sys.argv:
            if u.path in SHELF and time.time()-SHELF[u.path][0]<50: return s.out(200,SHELF[u.path][1],{'Cf-Cache-Status':'HIT','Age':str(int(time.time()-SHELF[u.path][0]))})
            s.keep=u.path
        r=random.Random(item)
        k=r.random()
        if item in UNIT:
            off=int(q['offset'][0]); lim=int(q['limit'][0]); un=UNIT[item]; n=50 if item==RE else 1; add={} if item==RE else {'qlt':1,'bonus_properties':['a']} if item==HE else {'qlt':4}
            if what=='lots':
                L=[(int(un*n*r.uniform(1,1.4)),n,START+r.randint(9000,170000),add) for _ in range(20)]+[(m[1],m[2],BASE[0]+m[3]+.5,m[4],BID.get(tuple(m[:4]))) for m in MINE if m[0]==item]
                if item==HE: L+=[(111000,1,START+5000,add),(112000,1,START+50000,add)]
                L.sort(key=lambda x:x[0]); L=[{'itemId':item,'amount':a,'startPrice':1,'currentPrice':(b or [None])[0],'buyoutPrice':p,'startTime':iso(START-7200),'endTime':iso(e),'additional':d} for p,a,e,d,*b in L]
                return s.out(200,{'total':len(L),'lots':L[off:off+lim]})
            P=[{'amount':m[2],'price':m[1],'time':iso(t),'additional':m[4]} for m,t in SOLD if m[0]==item]+[{'amount':n,'price':int(un*n*r.uniform(.95,1.05)),'time':iso(START-60-i*1800),'additional':add} for i in range(90)]
            return s.out(200,{'total':len(P),'prices':P[off:off+lim]})
        if item=='1pyq': # модули: общий номер, а имя складывается из трёх слов
            off=int(q['offset'][0]); lim=int(q['limit'][0]); T={'sledgehammer':60000,'marksman':90000,'wiggle_aff':20000}
            def mod():
                w=r.choice(list(T)); g=r.choice([0,0,0,1,2,3]); a=[{'definitionId':r.choice(['horizontal_recoil_pre','recoil_pre','ergonomics_pre']),'statsRandom':.5},{'definitionId':r.choice(['wiggle_suf','aim_switch_time_suf']),'type':1},{'definitionId':w,'type':2}]; r.shuffle(a)
                return T[w]*(1+g*4),{'qlt':g,'attributes':a}
            M=[mod() for _ in range(320)]
            if what=='lots':
                L=sorted([{'itemId':item,'amount':1,'startPrice':1,'currentPrice':None,'buyoutPrice':int(p*(.6 if i%19==0 else r.uniform(1,1.5))),'startTime':iso(START-7200),'endTime':iso(START+r.randint(9000,170000)),'additional':a} for i,(p,a) in enumerate(M[:120])],key=lambda x:x['buyoutPrice'])
                return s.out(200,{'total':len(L),'lots':L[off:off+lim]})
            P=[{'amount':1,'price':int(p*r.uniform(.95,1.05)),'time':iso(START-60-i*400),'additional':a} for i,(p,a) in enumerate(M)]
            return s.out(200,{'total':len(P),'prices':P[off:off+lim]})
        if item in LONG:
            un,per=LONG[item]; off=int(q['offset'][0]); lim=int(q['limit'][0]); now=time.time(); total=int((now-START+420*86400)*per/86400)
            if what=='lots': return s.out(200,{'total':9,'lots':[{'itemId':item,'amount':1,'startPrice':1,'currentPrice':None,'buyoutPrice':int(un*season(item,now)*(1+i/30)),'startTime':iso(now-7200),'endTime':iso(now+9000*(i+2)),'additional':{}} for i in range(9)]})
            P=[]
            for i in range(off,min(off+lim,total)):
                t=START-420*86400+(total-i)*86400/per; P.append({'amount':1,'price':int(un*season(item,t)*random.Random(total-i).uniform(.92,1.1)),'time':iso(t),'additional':{}})
            return s.out(200,{'total':total,'prices':P})
        far=item in FARM; art=item in ARTS
        if (far or art) and k<.3: k=.5
        if k<.1: return s.out(404,{'title':'Not found'})
        if k<.3: return s.out(200,{'total':0,'lots' if what=='lots' else 'prices':[]})
        base=10**r.uniform(3,7); off=int(q['offset'][0]); lim=int(q['limit'][0]); n=int(r.uniform(400,700)) if far or art else int(r.uniform(20,700)); now=START
        if what=='lots':
            m=r.randint(1,30)
            L=[{'itemId':item,'amount':1,'startPrice':1,'currentPrice':None,'buyoutPrice':int(base*(.7 if r.random()<.05 else r.uniform(1,1.5))),'startTime':iso(now),'endTime':iso(now+r.randint(3600,170000)),'additional':({'qlt':r.randint(0,2),'ptn':r.choice([0,0,0,0,5,15])} if art else {})} for _ in range(m)]
            if art:
                for x in L: x['buyoutPrice']=int(x['buyoutPrice']*(1+x['additional']['qlt'])*(1+x['additional']['ptn']/10))
            L.sort(key=lambda x:x['buyoutPrice']); return s.out(200,{'total':m,'lots':L[off:off+lim]},{'X-Ratelimit-Limit':'400','X-Ratelimit-Remaining':'300'})
        P=[{'amount':1,'price':int(base*r.uniform(.95,1.05)),'time':iso(now-i*r.uniform(300,900)),'additional':({'qlt':r.randint(0,2),'ptn':r.choice([0,0,0,0,5,15])} if art else {})} for i in range(n)]
        if art:
            for x in P: x['price']=int(x['price']*(1+x['additional']['qlt'])*(1+x['additional']['ptn']/10))
        if far:
            for i,x in enumerate(P):
                if i<60: x['price']=int(x['price']*(1.45 if item=='9dk7y' else 1.2))
        s.out(200,{'total':n,'prices':P[off:off+lim]},{'X-Ratelimit-Limit':'400','X-Ratelimit-Remaining':'300'})
ThreadingHTTPServer(('127.0.0.1',int(sys.argv[1])),H).serve_forever()
