// The same things go by different names on Windows, on Linux and on a Mac.

export type OS = 'windows' | 'linux' | 'darwin'
export const here = { os: 'windows' as OS, distro: '' }

const by = <T>(windows: T, linux: T, mac: T): T => ({ windows, linux, darwin: mac })[here.os]

export const onMac = () => here.os === 'darwin'
export const onWindows = () => here.os === 'windows'
/** Which computer: "this PC", "this Mac". */
export const pc = () => by('PC', 'computer', 'Mac')
export const thisPC = () => 'This ' + pc()
/** Where deleted files go. */
export const bin = () => by('Recycle Bin', 'Trash', 'Trash')
export const system = () => by('Windows', 'the system', 'macOS')
export const System = () => by('Windows', 'The system', 'macOS')
/** Who is asked for newer versions. */
export const registries = () => by('npm, PyPI, winget and Ollama', `npm, PyPI, GitHub, Ollama and ${here.distro || 'your system'}`, 'npm, PyPI, GitHub, Homebrew and Ollama')
/** The key for shortcuts. */
export const command = (e: KeyboardEvent) => (onMac() ? e.metaKey && !e.ctrlKey : e.ctrlKey) && !e.altKey
export const keyName = () => (onMac() ? '⌘' : 'Ctrl+')
