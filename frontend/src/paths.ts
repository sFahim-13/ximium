// Paths, shortened for people: which drive, which folder, and what tells the
// folders of two copies apart.

/** The drive a path is on, such as "X:". */
export const driveOf = (p = '') => /^[a-z]:/i.exec(p)?.[0].toUpperCase() ?? ''

/** The folder something lies in. */
export const folderOf = (p: string) => p.replace(/[\\/][^\\/]*$/, '')

/**
 * Where to look for a thing: the folder it lies in, or the one above when that
 * only repeats its name, as in "X:\Models\Tiny-7B\model.safetensors".
 */
export function homeOf(p: string, name: string): string {
  const own = name.replace(/ \([^)]*\)$/, '').toLowerCase() // without "(decoder)"
  const s = p.includes('\\') ? '\\' : '/'
  const dirs = folderOf(p).split(/[\\/]/)
  const at = dirs.map((d) => d.toLowerCase()).lastIndexOf(own)
  return (at > 0 ? dirs.slice(0, at) : dirs).join(s)
}

/**
 * What tells the folders of several copies apart. Folders at the end that all
 * of them share are left out, and of the rest only as many are kept as it takes
 * to be different: "X:\…\Game\tools" and "X:\…\Film\tools".
 */
export function apart(paths: string[]): string[] {
  const dirs = paths.map((p) => folderOf(p).split(/[\\/]+/))
  const tail = (a: string[], n: number) => a.slice(-n).join('/').toLowerCase()
  if (new Set(dirs.map((a) => tail(a, a.length))).size === 1) return paths.map(folderOf) // side by side
  let same = 0
  while (dirs.every((a) => a.length > same + 2 && tail(a, same + 1) === tail(dirs[0], same + 1))) same++ // a drive alone says too little
  const own = dirs.map((a) => a.slice(0, a.length - same))
  return own.map((a, i) => {
    const s = paths[i].includes('\\') ? '\\' : '/'
    let n = 2
    while (n < a.length && own.some((b, j) => j !== i && tail(b, n) === tail(a, n))) n++
    return (n >= a.length - 1 ? a : [a[0], '…', ...a.slice(-n)]).join(s)
  })
}
