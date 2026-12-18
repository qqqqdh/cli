import json, threading, time, urllib.request, urllib.error, socket
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
from concurrent.futures import ThreadPoolExecutor
from collections import Counter
MODELS=['gemma3:4b','llama3.1:8b']
def ollama(model,prompt):
    body=dict(model=model,prompt=prompt,stream=False,options=dict(temperature=0,seed=42,num_ctx=1024,num_predict=32),keep_alive='4m')
    req=urllib.request.Request('http://127.0.0.1:11434/api/generate',json.dumps(body).encode(),{'Content-Type':'application/json'})
    with urllib.request.urlopen(req,timeout=90) as r:
        d=json.load(r)
    return dict(answer=d['response'].strip(),tokens=d.get('eval_count'),input=d.get('prompt_eval_count'))

def server(port=0,backend=ollama,workers=1,waiting=2):
    slots=threading.BoundedSemaphore(workers+waiting)
    pool=ThreadPoolExecutor(max_workers=workers)
    stats=Counter()
    lock=threading.Lock()
    def run(d,start):
        wait=time.monotonic()-start
        for i,model in enumerate([d['model'],d.get('fallback')]):
            try:
                result=backend(model,d['prompt'])
                return 200,dict(**result,model=model,retry=i,queue_ms=round(wait*1000,2))
            except (TimeoutError,urllib.error.URLError,ConnectionError) as err:
                if isinstance(err,urllib.error.HTTPError) and err.code<500:return 502,{}
                if i or not d.get('fallback'):return 504 if isinstance(err,TimeoutError) else 502,{}
            except (KeyError,ValueError):return 502,{}
    class Handler(BaseHTTPRequestHandler):
        def log_message(self,*a):pass
        def emit(self,code,payload):
            data=json.dumps(payload).encode()
            self.send_response(code);self.send_header('Content-Type','application/json')
            self.send_header('Content-Length',str(len(data)));self.end_headers();self.wfile.write(data)
        def do_GET(self):
            with lock:snap=dict(stats)
            self.emit(200,snap) if self.path=='/metrics' else self.emit(404,{})
        def do_POST(self):
            if self.path!='/generate':return self.emit(404,{})
            try:
                n=int(self.headers['Content-Length'])
                if not 0<n<=16384:raise ValueError
                d=json.loads(self.rfile.read(n))
                if not isinstance(d,dict) or d.get('model') not in MODELS or not isinstance(d.get('prompt'),str) or not d['prompt'].strip() or d.get('fallback') not in [None,*MODELS] or d.get('fallback')==d['model']:raise ValueError
            except (ValueError,TypeError):return self.emit(400,{})
            start=time.monotonic()
            if not slots.acquire(False):code,result=429,{}
            else:
                try:code,result=pool.submit(run,d,start).result()
                finally:slots.release()
            result['ms']=round(1000*(time.monotonic()-start),2)
            with lock:
                stats[str(code)]+=1
                if code==200:
                    stats[result['model']]+=1;stats['recovered']+=result['retry']
            self.emit(code,result)
    class API(ThreadingHTTPServer):
        request_queue_size=32
        def server_close(self):
            super().server_close();pool.shutdown()
    return API(('127.0.0.1',port),Handler)

def post(s,model,prompt,fallback=None):
    req=urllib.request.Request('http://127.0.0.1:%d/generate'%s.server_port,json.dumps(dict(model=model,prompt=prompt,fallback=fallback)).encode(),{'Content-Type':'application/json'})
    try:
        with urllib.request.urlopen(req,timeout=210) as r:return r.status,json.load(r)
    except urllib.error.HTTPError as e:return e.code,json.load(e)
if __name__=='__main__':
    with server(8765) as s:s.serve_forever()
