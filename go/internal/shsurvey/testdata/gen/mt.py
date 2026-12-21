import random,math,json,sys
r=random.Random(5)
out=[]
for i in range(5000):
    a=r.uniform(-8,8); b=r.uniform(0.001,50); c=r.uniform(-3,3)
    out.append([a.hex(),b.hex(),c.hex(),math.cos(a).hex(),math.sin(a).hex(),math.log2(b).hex(),(2.0**c).hex(),(abs(a)**c).hex(), math.floor(a)])
json.dump(out,__import__("gzip").open("mt.json.gz","wt"))
print(sys.version)
