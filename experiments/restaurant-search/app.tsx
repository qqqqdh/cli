import React,{useMemo,useState,useEffect,useRef} from "react"
import {createRoot} from "react-dom/client"
import data from './restaurants.json'
type Place=typeof data[number]
const slug=(p:Place)=>p.url.split('/').pop()!
const categories=['전체',...new Set(data.map(p=>p.food))]
function read(){
 const p=new URLSearchParams(location.hash.slice(1)),cat=p.get('cat')||'전체'
 return {q:p.get('q')||'',cat:categories.includes(cat)?cat:'전체',id:p.get('id')||''}
}
function App(){
 const [state,set]=useState(read)
 const {q,cat,id}=state
 const last=useRef<HTMLButtonElement|null>(null),dialog=useRef<HTMLDialogElement>(null)
 const selected=data.find(p=>slug(p)===id)
 const results=useMemo(()=>data.filter(p=>(cat==='전체'||p.food===cat)&&[p.title,p.addr,p.food].some(s=>s.toLowerCase().includes(q.trim().toLowerCase()))),[cat,q])
 function change(next:Partial<typeof state>,push=false){
   const v={...state,...next}
   const url='#'+new URLSearchParams(v).toString()
   if(push)history.pushState({detail:true},'',url)
   else history.replaceState(null,'',url)
   set(v)
 }
 function close(){if(history.state?.detail)history.back();else change({id:''})}
 useEffect(()=>{const pop=()=>set(read());window.addEventListener('popstate',pop);return()=>window.removeEventListener('popstate',pop)},[])
 useEffect(()=>{
   const d=dialog.current!
   if(selected&&!d.open)d.showModal()
   else if(!selected&&d.open){d.close();last.current?.focus({preventScroll:true})}
 },[selected])
 const reset=()=>change({q:'',cat:'전체',id:''})
 return <main><header><b>SKUEAT</b><span>성결대학교 주변  /  식당 찾기</span></header>
 <h1>오늘은 어디서 먹을까요?</h1>
 <input type="search" aria-label="식당 검색" placeholder="가게 이름, 메뉴 또는 주소 검색" value={q} onChange={e=>change({q:e.target.value})}/>
 <nav aria-label="음식 분류">{categories.map(c=><button key={c} aria-pressed={cat===c} onClick={()=>change({cat:c})}>{c}</button>)}</nav>
 <section><strong role="status">{cat} · {results.length}곳</strong><button onClick={reset}>조건 초기화</button></section>
 <div className="grid">{results.map(p=><button key={slug(p)} className="card" onClick={e=>{last.current=e.currentTarget;change({id:slug(p)},true)}}>
 <small>{p.food}</small><strong>{p.title}</strong><span>{p.addr}</span></button>)}</div>
 {!results.length&&<aside>검색 결과가 없어요. 검색어나 분류를 바꿔 보세요.<br/><button onClick={reset}>전체 목록 보기</button></aside>}
 <dialog ref={dialog} onCancel={e=>{e.preventDefault();close()}} aria-labelledby="name">
 {selected&&<><small>{selected.food}</small><h2 id="name">{selected.title}</h2><p>{selected.addr}</p>
 <footer><button onClick={close}>목록으로</button><a target="_blank" rel="noopener noreferrer" href={'https://place.map.kakao.com/'+slug(selected)}>카카오맵에서 보기 ↗</a></footer></>}</dialog>
 </main>
}
createRoot(document.getElementById('root')!).render(<App/>)
