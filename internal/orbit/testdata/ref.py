import math, json, sys
from datetime import datetime, timedelta, timezone
from sgp4.api import Satrec, jday
from sgp4.propagation import gstime
lines=open('testdata/amateur.tle').read().splitlines()
tles={}
for i in range(0,len(lines),3):
    tles[int(lines[i+1][2:7])]=(lines[i].strip(),lines[i+1],lines[i+2])
LAT,LON,ALT=19.4326,-99.1332,2240.0
a=6378.137; f=1/298.257223563; e2=f*(2-f)
def obs_ecef():
    la,lo=math.radians(LAT),math.radians(LON); N=a/math.sqrt(1-e2*math.sin(la)**2); h=ALT/1000
    return ((N+h)*math.cos(la)*math.cos(lo),(N+h)*math.cos(la)*math.sin(lo),(N*(1-e2)+h)*math.sin(la))
O=obs_ecef()
def look(sat,t):
    jd,fr=jday(t.year,t.month,t.day,t.hour,t.minute,t.second+t.microsecond/1e6)
    e,r,v=sat.sgp4(jd,fr); assert e==0
    g=gstime(jd+fr)
    x= r[0]*math.cos(g)+r[1]*math.sin(g); y=-r[0]*math.sin(g)+r[1]*math.cos(g); z=r[2]
    rx,ry,rz=x-O[0],y-O[1],z-O[2]
    la,lo=math.radians(LAT),math.radians(LON)
    s= math.sin(la)*math.cos(lo)*rx+math.sin(la)*math.sin(lo)*ry-math.cos(la)*rz
    ea=-math.sin(lo)*rx+math.cos(lo)*ry
    zz= math.cos(la)*math.cos(lo)*rx+math.cos(la)*math.sin(lo)*ry+math.sin(la)*rz
    rng=math.sqrt(rx*rx+ry*ry+rz*rz)
    el=math.degrees(math.asin(zz/rng)); az=math.degrees(math.atan2(ea,-s))%360
    return az,el,rng
def rr(sat,t):
    return (look(sat,t+timedelta(seconds=0.5))[2]-look(sat,t-timedelta(seconds=0.5))[2])
start=datetime(2026,9,30,0,0,0,tzinfo=timezone.utc)
out={'station':[LAT,LON,ALT],'start':start.isoformat(),'looks':[],'passes':{}}
for norad in (25544,7530,44909):
    name,l1,l2=tles[norad]; sat=Satrec.twoline2rv(l1,l2)
    for m in (0,17,95,300,777):
        t=start+timedelta(minutes=m); az,el,rng=look(sat,t)
        out['looks'].append(dict(norad=norad,t=t.isoformat(),az=az,el=el,range=rng,rr=rr(sat,t)))
    # brute force passes, 1 s
    ps=[]; prev=look(sat,start)[1]; cur=None
    for s in range(1,86400):
        t=start+timedelta(seconds=s); el=look(sat,t)[1]
        if prev<=0<el: cur=dict(aos=t.isoformat(),max=el)
        if cur is not None and el>cur['max']: cur['max']=el; cur['tca']=t.isoformat()
        if prev>0>=el and cur is not None: cur['los']=t.isoformat(); ps.append(cur); cur=None
        prev=el
    out['passes'][norad]=ps
json.dump(out,open(sys.argv[1],'w'),indent=1)
print(len(out['looks']),{k:len(v) for k,v in out['passes'].items()})
