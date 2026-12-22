# Значок: ценник на верёвочке
import cairosvg,sys,struct,io
from PIL import Image
svg='''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256">
<path d="M70 20h150a18 18 0 0 1 18 18v180a18 18 0 0 1-18 18H70L18 176V80z" fill="#133432"/>
<path d="M76 34h142a6 6 0 0 1 6 6v176a6 6 0 0 1-6 6H76L32 171V85z" fill="#ffd24a"/>
<circle cx="66" cy="128" r="13" fill="#133432"/>
<path d="M112 194V72h42a35 35 0 0 1 0 70H94M94 168h52" fill="none" stroke="#133432" stroke-width="21"/>
</svg>'''
out=sys.argv[1]
png=cairosvg.svg2png(bytestring=svg.encode(),output_width=256,output_height=256)
open(out+'/icon.png','wb').write(png)
im=Image.open(io.BytesIO(png)); im.save(sys.argv[2],sizes=[(16,16),(24,24),(32,32),(48,48),(64,64),(128,128),(256,256)])
