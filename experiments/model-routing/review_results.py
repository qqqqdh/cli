from patches import tasks,score
import json,statistics,ast
from pathlib import Path
allowed={1:['x//10+(x%10>0)'],5:['x%2!=0'],6:['x.rstrip()'],7:['x.split(".")[1] if x.count(".")>0 else ""'],8:['max(0,x)','min(x,100)'],9:['sum(x for x in x if x>0)']}
raw=[json.loads(r) for r in Path('results.jsonl').read_text().splitlines()]
assert len(raw)==48
out={}
for i,t in enumerate(tasks):
    assert score(i,t[1])=='fail' and score(i,t[2])=='pass'
for row in raw:
    i=row['id'];v=score(i,row['answer'])
    if v=='unscored':
        norm=lambda e:ast.dump(ast.parse(e,mode='eval'))
        code=row['answer'].replace('```python','').replace('```','').strip().removeprefix('return ').strip()
        for expr in allowed.get(i,[]):
            if norm(expr)==norm(code):
                orig=tasks[i]
                try:
                    tasks[i]=(orig[0],expr,*orig[2:])
                    v=score(i,expr)
                finally:tasks[i]=orig
                break
    if v not in ['pass','fail']:print('check',i,row['answer'])
    row['reviewed']=v
assert all(r['reviewed'] in ['pass','fail'] for r in raw)
by={(r['arm'],r['id']):r for r in raw}
for arm in ['G','L','GL','LG']:
    vals=[];tokens=0;good=[]
    for i in range(12):
        seq=[by[arm,i]]
        if len(arm)==2:seq.append(by[arm[0],i])
        tokens+=sum(x['tokens']+x['input'] for x in seq)
        vals.append(sum(x['ms'] for x in seq)/1000)
        if seq[0]['reviewed']=='pass':good.append(i)
    out[arm]={'pass':len(good),'ids':good,'tokens':tokens,'median':statistics.median(vals)}
print(out)
Path('summary.json').write_text(json.dumps(out,indent=2))
Path('reviewed.json').write_text(json.dumps(raw,indent=2))
