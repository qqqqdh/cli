const fs=require('fs')
const js=require('esbuild').buildSync({entryPoints:['app.tsx'],bundle:true,minify:true,write:false,define:{'process.env.NODE_ENV':'"production"'},legalComments:'inline'}).outputFiles[0].text
fs.writeFileSync('index.html','<!doctype html><html lang="ko"><meta charset=utf-8><meta name="viewport" content="width=device-width,initial-scale=1"><title>SKUEAT · 성결대 주변 식당 찾기</title><style>'+fs.readFileSync('style.css','utf8')+'</style><div id="root"></div><script>'+js.replaceAll('</script','<\\/script')+'</script></html>')
