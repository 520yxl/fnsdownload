"""Render the Ark Download geometric mark using Python's standard library only."""
import math, pathlib, struct, zlib
ROOT=pathlib.Path(__file__).resolve().parent.parent
SAIL=[(60,142),(108,65),(108,142)]
SAIL2=[(148,86),(196,142),(148,142)]
HULL=[(48,158),(208,158),(184,194),(128,208),(72,194)]
ARROW=[(128,67),(128,145)]
CHEVRON=[(114,131),(128,145),(142,131)]
WAVE=[(78,220),(105,225),(128,220),(151,225),(178,220)]
SVG='''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256"><defs><linearGradient id="ocean" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#1749bd"/><stop offset="1" stop-color="#0798ab"/></linearGradient></defs><rect width="256" height="256" rx="56" fill="url(#ocean)"/><path d="M60 142L108 65V142Z" fill="#fff"/><path d="M148 86L196 142H148Z" fill="#77e8ed"/><path d="M48 158H208L184 194L128 208L72 194Z" fill="#fff"/><path d="M128 67V145M114 131L128 145L142 131" fill="none" stroke="#77e8ed" stroke-width="12" stroke-linecap="round" stroke-linejoin="round"/><path d="M78 220L105 225L128 220L151 225L178 220" fill="none" stroke="#77e8ed" stroke-width="6" stroke-linecap="round" stroke-linejoin="round"/></svg>'''
def poly(x,y,points):
    inside=False
    for a,b in zip(points,points[1:]+points[:1]):
        if (a[1]>y)!=(b[1]>y) and x<(b[0]-a[0])*(y-a[1])/(b[1]-a[1])+a[0]: inside=not inside
    return inside
def stroke(x,y,points,width):
    for a,b in zip(points,points[1:]):
        dx,dy=b[0]-a[0],b[1]-a[1];t=max(0,min(1,((x-a[0])*dx+(y-a[1])*dy)/(dx*dx+dy*dy)))
        if (x-a[0]-t*dx)**2+(y-a[1]-t*dy)**2<=(width/2)**2:return True
    return False
def pixel(x,y):
    cx=max(56,min(200,x));cy=max(56,min(200,y))
    if (x-cx)**2+(y-cy)**2>56**2:return (0,0,0,0)
    t=max(0,min(1,(x+y)/512));c=tuple(round(a+(b-a)*t) for a,b in zip((23,73,189),(7,152,171)))+(255,)
    if poly(x,y,SAIL) or poly(x,y,HULL):c=(255,255,255,255)
    if poly(x,y,SAIL2) or stroke(x,y,ARROW,12) or stroke(x,y,CHEVRON,12) or stroke(x,y,WAVE,6):c=(119,232,237,255)
    return c
def chunk(kind,data):return struct.pack('>I',len(data))+kind+data+struct.pack('>I',zlib.crc32(kind+data)&0xffffffff)
def png(size):
    scale=256/size;samples=4 if size<=256 else 1;raw=bytearray()
    for y in range(size):
        raw.append(0)
        for x in range(size):
            values=[pixel((x+(sx+.5)/samples)*scale,(y+(sy+.5)/samples)*scale) for sy in range(samples) for sx in range(samples)]
            # Premultiplied averaging preserves clean transparent corners.
            alpha=sum(v[3] for v in values)/len(values)
            raw.extend([round(sum(v[k]*v[3] for v in values)/sum(v[3] for v in values)) if alpha else 0 for k in range(3)]+[round(alpha)])
    return b'\x89PNG\r\n\x1a\n'+chunk(b'IHDR',struct.pack('>IIBBBBB',size,size,8,6,0,0,0))+chunk(b'IDAT',zlib.compress(bytes(raw),9))+chunk(b'IEND',b'')
if __name__=='__main__':
    for name in ['assets/brand/ark-download.svg','frontend/src/assets/ark-download.svg']:
        p=ROOT/name;p.parent.mkdir(parents=True,exist_ok=True);p.write_text(SVG+'\n',encoding='utf-8')
    for size,names in [(64,['ICON.PNG','app/ui/images/icon_64.png','app/ui/images/icon_0.png','app/ui/images/icon_1.png']),(256,['ICON_256.PNG','app/ui/images/icon_256.png','assets/brand/ark-download-256.png']),(512,['assets/brand/ark-download-512.png'])]:
        data=png(size)
        for name in names:(ROOT/name).write_bytes(data)
        print('Rendered',size)

