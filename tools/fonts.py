# Готовит шрифты для окошка поверх игры: python tools/fonts.py папка_google_fonts overlayfonts
import sys
from fontTools.ttLib import TTFont
from fontTools.varLib import instancer
from fontTools import subset
src,out=sys.argv[1],sys.argv[2]
chars=list(range(0x20,0x7f))+list(range(0xa0,0x100))+list(range(0x400,0x460))+[0x490,0x491,0x2013,0x2014,0x2018,0x2019,0x201c,0x201d,0x201e,0x2026,0x2116,0x2212,0x2191,0x2193]
for path,w,name in (('ofl/sofiasans/SofiaSans[wght].ttf',500,'text'),('ofl/sofiasans/SofiaSans[wght].ttf',700,'bold'),('ofl/sofiasansextracondensed/SofiaSansExtraCondensed[wght].ttf',800,'tight')):
    f=instancer.instantiateVariableFont(TTFont(f'{src}/{path}'),{'wght':w})
    # По умолчанию в шрифте болгарские буквы, русские спрятаны в замене locl. Ставим их сразу.
    g=f['GSUB'].table; swap={}
    for s in g.ScriptList.ScriptRecord:
        if s.ScriptTag!='cyrl': continue
        for l in s.Script.LangSysRecord:
            if l.LangSysTag.strip()!='RUS': continue
            for i in l.LangSys.FeatureIndex:
                fr=g.FeatureList.FeatureRecord[i]
                if fr.FeatureTag!='locl': continue
                for li in fr.Feature.LookupListIndex:
                    for st in g.LookupList.Lookup[li].SubTable:
                        st=getattr(st,'ExtSubTable',st)
                        if hasattr(st,'mapping'): swap.update(st.mapping)
    n=0
    for t in f['cmap'].tables:
        for u,gl in list(t.cmap.items()):
            if gl in swap: t.cmap[u]=swap[gl]; n+=1
    o=subset.Options(); o.layout_features=['kern']; o.hinting=False; o.name_IDs=[0,1,2,13,14]; o.glyph_names=False
    s=subset.Subsetter(o); s.populate(unicodes=chars); s.subset(f); f.save(f'{out}/{name}.ttf'); print(name,len(swap),n)
