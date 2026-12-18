// Fetch the same public inputs used for the December 18 experiment.
const fs = require('node:fs')
const crypto = require('node:crypto')
const base = 'https://raw.githubusercontent.com/skucoc26-eng/skueat/37442e0404fbd5d0d13bdd6a235040ff8b3322ad/cmd/'
async function prepare() {
  for (const [file, expected] of Object.entries({
    'restaurants.json': 'fd6f147723e9054a8aa47dda930b1511cb14686e',
    'index.html': 'f20d07fb7bd7b1db36d232f236972e006501fa53'
  })) {
    const path = file === 'index.html' ? 'original.html' : file
    const hash = buf => crypto.createHash('sha1').update('blob '+buf.length+'\0').update(buf).digest('hex')
    if (fs.existsSync(path) && hash(fs.readFileSync(path)) === expected) continue
    const res = await fetch(base+file)
    if (!res.ok) throw Error(file+' HTTP '+res.status)
    const buf = Buffer.from(await res.arrayBuffer())
    if (hash(buf) !== expected) throw Error('Unexpected file version: '+file)
    fs.writeFileSync(path,buf)
  }
}
prepare().catch(e=>{ console.error(e);process.exitCode=1 })
