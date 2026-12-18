const {chromium}=require('playwright'),fs=require('fs'),{pathToFileURL}=require('url'),assert=require('assert').strict
;(async()=>{const b=await chromium.launch({channel:'msedge',headless:true})
try{
 const p=await b.newPage({javaScriptEnabled:false})
 await p.route('https://**/*',r=>r.abort())
 await p.goto(pathToFileURL('../original.html').href)
 console.log('original',await p.locator('.res-card').count(),await p.locator('meta[name=description]').count())
 const list=pathToFileURL('site/index.html').href
 await p.goto(list)
 const data=JSON.parse(fs.readFileSync('../restaurants.json','utf8'))
 const urls=await p.locator('li a').evaluateAll(nodes=>nodes.map(a=>a.href))
 assert.equal(urls.length,230)
 for(const w of [390,1366]){
 await p.setViewportSize({width:w,height:800})
 assert.equal(await p.evaluate(()=>document.documentElement.scrollWidth),w)
 await p.screenshot({path:w+'.png'})
 }
 const pages=urls.map(u=>fs.readFileSync(new URL(u),'utf8'))
 const result=await p.evaluate(arr=>arr.map(h=>{const d=new DOMParser().parseFromString(h,'text/html');return [d.title,d.querySelector('h1').textContent,d.querySelector('meta[name=description]').content,d.querySelector('article a').href]}),pages)
 for(let i=0;i<230;i++){const x=data[i],r=result[i];assert.equal(r[1],x.title);assert(r[0].includes(x.title)&&r[2].includes(x.addr)&&r[3].endsWith(new URL(x.url).pathname))}
 console.log('validated',result.length,'titles',new Set(result.map(r=>r[0])).size)
 await p.locator('li a').first().click()
 assert.equal(await p.locator('h1').innerText(),data[0].title)
 await p.screenshot({path:'detail.png'})
}finally{await b.close()}})()
