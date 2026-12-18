from router import *
from pathlib import Path
import http.client
def post(s,model,prompt,fallback=None):
    c=http.client.HTTPConnection('127.0.0.1',s.server_port,timeout=70)
    try:
        c.request('POST','/generate',json.dumps(dict(model=model,prompt=prompt,fallback=fallback)),{'Content-Type':'application/json'})
        r=c.getresponse()
        return r.status,json.loads(r.read())
    finally:c.close()
gate=threading.Event()
def fake(model,prompt):
    if prompt=='hold':assert gate.wait(60)
    if prompt=='down' or (prompt=='slow' and model==MODELS[0]):raise TimeoutError()
    return {'answer':'ok'}
def run():
    gate.clear()
    with server(backend=fake) as s:
        threading.Thread(target=s.serve_forever,daemon=True).start()
        with ThreadPoolExecutor(8) as clients:
            calls=[clients.submit(post,s,MODELS[0],'hold') for i in range(8)]
            until=time.monotonic()+45
            while sum(x.done() for x in calls)<5 and time.monotonic()<until:time.sleep(.01)
            gate.set()
            codes=Counter(f.result()[0] for f in calls)
        assert codes=={200:3,429:5},codes
        assert post(s,'unknown','test')[0]==400
        assert post(s,MODELS[0],'slow')[0]==504
        result=post(s,MODELS[0],'slow',MODELS[1])
        assert result[0]==200 and result[1]['model']==MODELS[1] and result[1]['retry']==1
        assert post(s,MODELS[0],'down',MODELS[1])[0]==504
        c=http.client.HTTPConnection('127.0.0.1',s.server_port,timeout=15)
        c.request('GET','/metrics')
        metrics=json.loads(c.getresponse().read());c.close()
        assert metrics['recovered']==1 and metrics['504']==2 and metrics['200']==4
        s.shutdown()
        return dict(burst=codes,metrics=metrics)
rows=[run() for _ in range(10)]
Path('test_api.json').write_text(json.dumps(rows,indent=2))
print('10 rounds passed',rows[0])
