import concurrent.futures,json,os,statistics,time,urllib.request,urllib.error
base=os.environ["MANDAL_LOAD_BASE"]
def req(method,path,body=None,token=None):
 d=None if body is None else json.dumps(body).encode(); h={"Content-Type":"application/json"}
 if token: h["Authorization"]="Bearer "+token
 t=time.perf_counter()
 try:
  with urllib.request.urlopen(urllib.request.Request(base+path,data=d,headers=h,method=method),timeout=10) as r: out=json.load(r)["data"]
 except urllib.error.HTTPError as e:
  raise RuntimeError(f"{method} {path}: HTTP {e.code} {e.read().decode()}") from e
 return time.perf_counter()-t,out
_,login=req("POST","/api/v2/auth/login",{"usernameOrPhone":"admin","password":"TestPass!234"}); token=login["accessToken"]
_,f=req("POST","/api/v2/mandals/mnd_one/festivals",{"name":"Load","year":"2027","startDate":"2027-09-01","endDate":"2027-09-10"},token=token); path="/api/v2/festivals/"+f["id"]
d={"clientId":"same","donorName":"Test","area":"A","amountPaise":100,"paymentMode":"CASH","receiptType":"DIGITAL"}
def post(i): return req("POST",path+"/donations",d if i<20 else {**d,"clientId":str(i)},token)
start=time.perf_counter()
with concurrent.futures.ThreadPoolExecutor(max_workers=20) as ex: rows=list(ex.map(post,range(100)))
elapsed=time.perf_counter()-start; lat=sorted(x[0] for x in rows)
assert len({x[1]["id"] for x in rows[:20]})==1 and len({x[1]["id"] for x in rows[20:]})==80
_,fund=req("GET",path+"/funds",token=token); _,ledger=req("GET",path+"/ledger?limit=100",token=token)
assert fund["collectorCashPaise"]==8100 and len(ledger)==81,(fund,len(ledger))
print(json.dumps({"requests":100,"concurrency":20,"seconds":round(elapsed,3),"rps":round(100/elapsed,1),"p50_ms":round(statistics.median(lat)*1000,2),"p95_ms":round(lat[94]*1000,2),"max_ms":round(lat[-1]*1000,2),"unique_writes":81,"ledger_rows":len(ledger),"result":"PASS"}))
