from router import *
from pathlib import Path
import ast,re,tempfile
# Only compile pre-approved expressions. Model output never executes directly.
tasks=[
('return last element','x[0]','x[-1]',[[4,2],[5],[0,1,3]], [2,5,3]),
('nonnegative integer, round UP to number of 10-item pages','x//10','(x+9)//10',[0,1,10,11,30],[0,1,1,2,3]),
('count distinct values','len(x)','len(set(x))',[[1,1,4],[],[1,1,1]],[2,0,1]),
('reverse the string','x[::1]','x[::-1]',['abc','','Aa'],['cba','','aA']),
('keep only the first 3 elements','x[:2]','x[:3]',[[1,2,3,4],[1],[]],[[1,2,3],[1],[]]),
('check integer is even','x%2==1','x%2==0',[-1,0,2,3],[False,True,True,False]),
('remove spaces at both ends','x.lstrip()','x.strip()',[' a ','a  b ',' b'],['a','a  b','b']),
('return the file extension after the last dot','x.split(".")[1]','x.split(".")[-1]',['a.b.c','z.py','.env'],['c','py','env']),
('clamp integer to interval 0 through 100','min(100,x)','max(0,min(100,x))',[-4,0,6,101],[0,0,6,100]),
('sum positive integers only','sum(x)','sum(i for i in x if i>0)',[[1,-2,3],[],[-2]],[4,0,0]),
('sort list in descending order','sorted(x)','sorted(x,reverse=True)',[[3,1,2],[],[0,0]],[[3,2,1],[],[0,0]]),
('is string a palindrome','x==x[::1]','x==x[::-1]',['abc','aba','aa','ab'],[False,True,True,False])]
def score(i,raw):
    desc,bug,good,xs,ys=tasks[i]
    alt={1:['-(-x//10)','(x+10-1)//10'],5:['not x%2','x%2!=1'],7:['x.rsplit(".",1)[-1]','x.rsplit(".",1)[1]'],8:['min(100,max(0,x))'],9:['sum(n for n in x if n>0)','sum(num for num in x if num>0)'],10:['sorted(x)[::-1]']}
    clean=raw.replace('```python','').replace('```','').strip().removeprefix('return ').strip()
    norm=lambda a:ast.dump(ast.parse(a,mode='eval'))
    try:tree=norm(clean)
    except SyntaxError:return 'format'
    for expr in [bug,good,*alt.get(i,[])]:
        if tree!=norm(expr):continue
        with tempfile.TemporaryDirectory() as td:
            p=Path(td)/'sample.py'
            p.write_text('def f(x):\n    return '+bug+'\n')
            p.write_text(p.read_text().replace(bug,expr))
            env={};exec(compile(p.read_text(),str(p),'exec'),env)
            return 'pass' if [env['f'](x) for x in xs]==ys else 'fail'
    return 'unscored'
if __name__=='__main__':
    for i,t in enumerate(tasks):
        assert score(i,t[1])=='fail' and score(i,t[2])=='pass'
    path=Path('results.jsonl')
    logs={(r['arm'],r['id']):r for r in map(json.loads,path.read_text().splitlines())} if path.exists() else {}
    with server() as s:
        threading.Thread(target=s.serve_forever,daemon=True).start()
        for arm,model in [('G',MODELS[0]),('L',MODELS[1]),('GL',MODELS[1]),('LG',MODELS[0])]:
            for i,t in enumerate(tasks):
                if (arm,i) in logs:continue
                prompt=f'Fix this Python function. Task: {t[0]}.\ndef f(x): return {t[1]}'
                if len(arm)==2:prompt+='\nCheck this proposed replacement, keep if correct or fix it: '+logs[arm[0],i]['answer']
                prompt+='\nOutput ONLY the corrected Python expression after return, using x. One line, no explanation.'
                code,r=post(s,model,prompt)
                if code!=200:raise RuntimeError(code)
                row=dict(id=i,arm=arm,status=score(i,r['answer']),**r);logs[arm,i]=row
                with path.open('a') as f:f.write(json.dumps(row)+'\n')
                print(arm,i,row['status'],flush=True)
        s.shutdown()
