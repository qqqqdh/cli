import * as React from 'react'
import {renderToStaticMarkup} from 'react-dom/server'
import {readFileSync,writeFileSync,mkdirSync} from 'node:fs'
import {strict as assert} from 'node:assert'
type Place=Readonly<{title:string;food:string;addr:string;url:string}>
const items:Place[]=JSON.parse(readFileSync('../restaurants.json','utf8'))
const slug=(p:Place)=>new URL(p.url).pathname.split('/').pop()!
const ids=items.map(slug)
assert.equal(items.length,230)
assert.equal(new Set(ids).size,items.length)
assert(ids.every(id=>/^\d+$/.test(id)))
const css='body{font:16px Malgun Gothic,sans-serif;margin:auto;padding:5vw;max-width:960px;background:#f6f9fc;color:#15263b}a{color:#006b61;text-decoration:none}h1{font-size:clamp(22px,4vw,34px)}ul{list-style:none;padding:0;display:grid;grid-template-columns:repeat(auto-fit,minmax(min(265px,100%),1fr));gap:12px}li,article{background:white;border:1px solid #dce6ea;padding:22px;border-radius:14px}strong,small{display:block;margin-bottom:8px}small{color:#006b61}span{color:#516378;font-size:14px}a:focus-visible{outline:3px solid blue}'
function Page({p}:{p?:Place}){
 const title=p?p.title+' · '+p.food+' | SKUEAT':'성결대 주변 식당 230곳 | SKUEAT'
 const desc=p?p.title+' · '+p.addr+' · '+p.food:'학교 근처 식당의 메뉴와 주소를 찾고 카카오맵에서 위치를 확인하세요.'
 return <html lang="ko"><head><meta charSet="utf-8"/><meta name="viewport" content="width=device-width, initial-scale=1"/><title>{title}</title><meta name="description" content={desc}/><style>{css}</style></head><body><main>
 <a href="index.html">SKUEAT　 /　 성결대 맛집 지도</a>
 {p?<article><h1>{p.title}</h1><p>{p.food}</p><p>{p.addr}</p><a href={'https://place.map.kakao.com/'+slug(p)}>카카오맵에서 위치 보기 →</a></article>:
 <><h1>성결대 주변 식당 {items.length}곳</h1><ul>{items.map(i=><li key={slug(i)}><a href={slug(i)+'.html'}><small>{i.food}</small><strong>{i.title}</strong><span>{i.addr}</span></a></li>)}</ul></>}
 </main></body></html>
}
mkdirSync('site',{recursive:true})
for(const p of [undefined,...items]){
 const html='<!doctype html>'+renderToStaticMarkup(<Page p={p}/>)
 writeFileSync('site/'+(p?slug(p):'index')+'.html',html)
}
