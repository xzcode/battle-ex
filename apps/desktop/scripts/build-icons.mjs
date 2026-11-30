// Copy is unnecessary: the approved ICO is tracked, and every invocation verifies its bytes.
import {readFileSync} from 'node:fs'
import {createHash} from 'node:crypto'
const url=new URL('../src-tauri/icons/icon.ico',import.meta.url)
const b=readFileSync(url)
if(createHash('sha256').update(b).digest('hex')!=="fd60309f24800b7e731093d18ed20247a63eac8a05a2e99cdb1b97c164638a23")throw new Error('EX Brand ICO checksum mismatch')
console.log('Verified pinned Battle EX ICO')
