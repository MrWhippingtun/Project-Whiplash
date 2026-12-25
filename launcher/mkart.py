import struct,io,cv2,numpy as np,sys
from PIL import Image,ImageDraw,ImageFont,ImageFilter
W,H=1280,720;B='/home/claude/fonts/package/700Bold/Oswald_700Bold.ttf'
src=cv2.imread(sys.argv[1]) if len(sys.argv)>1 else None
if src is not None:
    im=src.copy()
    # cover the two fighters with nearby parts of the same scene
    def patch(poly,dx,dy,soft=2.2):
        m=np.zeros(im.shape[:2],np.uint8);cv2.fillPoly(m,[np.array(poly)],255);m=cv2.GaussianBlur(m,(0,0),soft).astype(np.float32)[...,None]/255
        p=cv2.warpAffine(src,np.float32([[1,0,dx],[0,1,dy]]),(im.shape[1],im.shape[0]),borderMode=cv2.BORDER_REFLECT)
        im[:]=(p*m+im*(1-m)).astype(np.uint8)
    # left one, from the rocks beside it; right one, from the rubble further left
    patch([(1196,560),(1296,562),(1300,640),(1322,700),(1328,838),(1086,838),(1090,790),(1120,716),(1118,650),(1150,612),(1190,604)],262,0)
    patch([(1466,546),(1586,546),(1592,600),(1592,840),(1436,840),(1440,786),(1462,742),(1410,722),(1410,666),(1450,650)],838,0)
    patch([(1586,556),(1600,556),(1622,650),(1624,726),(1600,736),(1586,730)],0,150)
    patch([(1582,722),(1600,722),(1640,800),(1640,842),(1582,842)],560,0)
    cv2.imwrite('art/scene.png',cv2.resize(im,(W,H),interpolation=cv2.INTER_AREA))
bg=Image.open('art/scene.png').convert('RGB')
def grad(f,w=W,h=H):return Image.fromarray(np.fromfunction(np.vectorize(f),(h,w)).clip(0,255).astype(np.uint8)) if False else f
x=np.linspace(0,W-1,W)[None,:].repeat(H,0);y=np.linspace(0,H-1,H)[:,None].repeat(W,1)
def shade(im,a,c=(10,7,24)):
    m=Image.fromarray((np.clip(a,0,1)*255).astype(np.uint8));o=im.copy();o.paste(c,(0,0),m);return o
title=shade(bg,.88*np.clip(1-(x-250)/430,0,1)**1.2)
sel=shade(bg,np.maximum(.86*np.clip((y-430)/70,0,1),.30*np.clip((120-y)/120,0,1))+0)
sel=shade(sel,.62*np.clip(1-np.minimum(x,W-1-x)/430,0,1)**.8)
plain=shade(bg.filter(ImageFilter.GaussianBlur(14)),np.full((H,W),.72))
name=open('name.txt').read().strip().upper();lg=Image.new('RGBA',(620,240));d=ImageDraw.Draw(lg);q=190
while ImageFont.truetype(B,q).getlength(name)>470:q-=2
f=ImageFont.truetype(B,q);d.text((5,15),name,font=f,fill=(10,6,26,170));d.text((0,10),name,font=f,fill=(255,255,255,255));bb=d.textbbox((0,10),name,font=f)
d.rectangle((2,bb[3]+14,122,bb[3]+19),fill=(255,72,104,255))
S=[(10,0,title),(10,1,lg),(10,4,plain),(10,5,sel)]
hd=b'';data=b'';pal=b'\0\0\0\xff'*256;off=len(pal)
for g,i,m in S:
    b=io.BytesIO();m.convert('RGBA').save(b,'PNG',compress_level=9);p=struct.pack('<I',m.width*m.height*4)+b.getvalue()
    hd+=struct.pack('<HHHHhhHBBIIHH',g,i,m.width,m.height,0,0,0,12,32,off+len(data),len(p),0,0);data+=p
po=512+len(hd);ph=struct.pack('<HHHHII',1,1,256,0,0,len(pal));lo=po+16;L=pal+data
h=b'ElecbyteSpr\0'+bytes([0,1,0,2])+bytes(20)+struct.pack('<IIIIIIII',512,len(S),po,1,lo,len(L),lo+len(L),0)
open('title.sff','wb').write(h.ljust(512,b'\0')+hd+ph+L)
# select screen boxes, 100x100 and scaled to the grid
def box(fill,edge,w,tab=None,right=False):
    s=4;m=Image.new('RGBA',(100*s,100*s));d=ImageDraw.Draw(m)
    if fill:
        for yy in range(100*s):
            t=yy/(100*s);d.line((0,yy,400,yy),fill=tuple(int(a+(b-a)*t) for a,b in zip(fill[0],fill[1])))
    if w:d.rectangle((0,0,399,399),outline=edge,width=w*s)
    if tab:
        a=(400-34*s,0,399,22*s) if right else (0,0,34*s,22*s);d.rectangle(a,fill=edge);ff=ImageFont.truetype(B,17*s);tw=ff.getlength(tab);d.text(((a[0]+a[2]-tw)/2,-3*s),tab,font=ff,fill=(255,255,255,255))
    return m.resize((100,100),Image.LANCZOS)
box(((58,50,92,235),(24,20,44,235)),(146,136,190,255),2).save('art/9100_0.png')
box(None,(255,112,36,255),6,'P1').save('art/9100_1.png');box(None,(40,190,255,255),6,'P2',True).save('art/9100_2.png')
box(((255,112,36,70),(255,112,36,130)),(255,112,36,255),6,'P1').save('art/9100_3.png');box(((40,190,255,70),(40,190,255,130)),(40,190,255,255),6,'P2',True).save('art/9100_4.png')
o=title.convert('RGBA');o.alpha_composite(lg,(84,70));Image.fromarray(np.vstack([np.array(o.convert('RGB')),np.array(sel)])).save('/tmp/art.png')
