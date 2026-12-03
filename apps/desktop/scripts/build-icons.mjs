// Copy is unnecessary: the approved ICO is tracked, and every invocation verifies its bytes.
import {readFileSync} from 'node:fs'
import {createHash} from 'node:crypto'
const url=new URL('../src-tauri/icons/icon.ico',import.meta.url)
const b=readFileSync(url)
if(createHash('sha256').update(b).digest('hex')!=="12a63c7490f2ee7768197a4399eb3f9fb44c2885cc26147b209da351f837505e")throw new Error('EX Brand ICO checksum mismatch')
console.log('Verified pinned EX Battle ICO')
