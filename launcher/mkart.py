import struct,math,random
from PIL import Image,ImageDraw,ImageFont,ImageFilter,ImageChops
W,H=1280,720;F='/home/claude/fonts/package/700Bold/Oswald_700Bold.ttf';random.seed(4)
def noise(w,h,o,tile=False):
    a=Image.new('L',(w,h))
    for k in range(o,o+4):
        n=Image.effect_noise((max(2,w>>(8-k)),max(2,h>>(8-k))),90)
        if tile:
            t=Image.new('L',(n.width*3,n.height));[t.paste(n,(i*n.width,0)) for i in range(3)];t=t.resize((w*3,h),3).crop((w,0,2*w,h))
        else:t=n.resize((w,h),3)
        a=Image.blend(a,t,.5 if k>o else 1)
    return a
# a red moon over dark mountains, near-black on the left for the text
def soft(w,h):
    a=Image.new('L',(w,h),0);acc=None
    for q,wt in((3,.5),(6,.27),(12,.14),(24,.09)):
        n=Image.effect_noise((q*2,q),70);t=Image.new('L',(q*6,q));[t.paste(n,(i*q*2,0)) for i in range(3)]
        t=t.resize((w*3,h),Image.BICUBIC).crop((w,0,2*w,h));acc=t if acc is None else Image.blend(acc,t,wt/(wt+.5))
    return acc
def noise(w,h,o,tile=False):return soft(w,h)
MX,MY,R=905,300,205
bg=Image.new('RGB',(W,H),(8,7,10));g=Image.new('L',(W,H));d=ImageDraw.Draw(g)
d.ellipse((MX-430,MY-430,MX+430,MY+430),fill=95);g=g.filter(ImageFilter.GaussianBlur(130));bg.paste((150,22,20),(0,0),g)
m=Image.new('L',(W*2,H*2));ImageDraw.Draw(m).ellipse(((MX-R)*2,(MY-R)*2,(MX+R)*2,(MY+R)*2),fill=255);m=m.resize((W,H),Image.LANCZOS)
moon=Image.new('RGB',(1,H));[moon.putpixel((0,y),tuple(int(p+(q-p)*max(0,min(1,(y-MY+R)/(2*R)))) for p,q in zip((226,58,40),(120,14,20)))) for y in range(H)]
bg.paste(moon.resize((W,H)),(0,0),m)
hz=soft(W,H).point(lambda v:max(0,min(120,int((v-118)*1.7))));bg.paste((40,8,12),(0,0),ImageChops.multiply(hz,m))
def ridge(y0,amp,col,seed,rim):
    r=random.Random(seed);p=[r.uniform(-1,1) for _ in range(400)]
    def f(x):
        v=0
        for fr,am in((.006,1),(.014,.55),(.035,.24),(.09,.1),(.2,.045)):
            t=x*fr+seed*7;i=int(t);k=t-i;v+=am*(p[i%400]*(1-k)+p[(i+1)%400]*k)
        return y0-amp*v
    pts=[(x*2,f(x)*2) for x in range(-2,W+3)];k=Image.new('L',(W*2,H*2));ImageDraw.Draw(k).polygon(pts+[(W*2+9,H*2),(-9,H*2)],fill=255);k=k.resize((W,H),Image.LANCZOS)
    bg.paste(col,(0,0),k)
    if rim:e=ImageChops.subtract(k,ImageChops.offset(k,0,2));bg.paste((200,54,38),(0,0),ImageChops.multiply(e,g.point(lambda v:min(255,int(v*2.6)))))
    mist=Image.new('L',(1,H));[mist.putpixel((0,y),max(0,min(70,int((y-y0)*.55)))) for y in range(H)];bg.paste((58,12,16),(0,0),ImageChops.multiply(mist.resize((W,H)),k))
ridge(455,70,(34,9,14),3,True);ridge(525,62,(19,7,11),8,True);ridge(610,48,(8,6,9),5,False)
sh=Image.new('L',(W,1));[sh.putpixel((x,0),int(245*max(0,1-max(0,x-330)/330))) for x in range(W)];bg.paste((9,8,11),(0,0),sh.resize((W,H)))
plain=Image.new('RGB',(W,H),(12,10,14));plain.paste((96,18,16),(0,0),g.filter(ImageFilter.GaussianBlur(40)).point(lambda v:int(v*.5)))
sm=soft(1280,720).point(lambda v:max(0,min(80,int((v-112)*1.5))));v=Image.new('L',(1,H));[v.putpixel((0,y),int(255*min(1,y/500))) for y in range(H)]
smoke=Image.merge('RGBA',[Image.new('L',(W,H),110),Image.new('L',(W,H),24),Image.new('L',(W,H),28),ImageChops.multiply(sm,v.resize((W,H)))])
em=Image.new('RGBA',(W,H));d=ImageDraw.Draw(em)
for i in range(70):
    x,y,r=random.randint(420,W-6),random.randint(4,H-6),random.choice([1,1,1.5,2]);d.ellipse((x-r,y-r,x+r,y+r),fill=(255,random.randint(110,190),60,random.randint(90,230)))
name=open('name.txt').read().strip().upper();lg=Image.new('RGBA',(620,240));d=ImageDraw.Draw(lg);y=0
for w in name.split()[:2]:
    q=96 if len(name.split())>1 else 190
    while ImageFont.truetype(F,q).getlength(w)>520:q-=2
    f=ImageFont.truetype(F,q);d.text((0,y if len(name.split())>1 else 10),w,font=f,fill=(244,240,236,255));y+=int(q*1.08)
d.rectangle((2,y+34,122,y+39),fill=(214,40,34,255))
S=[(10,0,bg.convert('RGBA'),0,0),(10,1,lg,0,0),(10,2,smoke,0,0),(10,3,em,0,0),(10,4,plain.convert('RGBA'),0,0)]
import io
hd=b'';data=b'';ns=len(S);base=512
for gr,it,im,ax,ay in S:
    b=io.BytesIO();im.save(b,'PNG');p=struct.pack('<I',im.width*im.height*4)+b.getvalue()
    hd+=struct.pack('<HHHHhhHBBIIHH',gr,it,im.width,im.height,ax,ay,0,12,32,len(data),len(p),0,0);data+=p
pal=b'\0\0\0\xff'*256;po=base+len(hd);ph=struct.pack('<HHHHII',1,1,256,0,0,len(pal));off=[len(pal)];lo=po+len(ph)
hd2=b''.join(hd[i*28:i*28+16]+struct.pack('<I',struct.unpack('<I',hd[i*28+16:i*28+20])[0]+len(pal))+hd[i*28+20:i*28+28] for i in range(ns))
L=pal+data;h=b'ElecbyteSpr\0'+bytes([0,1,0,2])+bytes(20)+struct.pack('<IIIIIIII',base,ns,po,1,lo,len(L),lo+len(L),0);h=h.ljust(512,b'\0')
open('title.sff','wb').write(h+hd2+ph+L)
o=bg.convert('RGBA');o.alpha_composite(smoke);o.alpha_composite(em);o.alpha_composite(lg,(84,70));o.convert('RGB').save('/tmp/art.png')
