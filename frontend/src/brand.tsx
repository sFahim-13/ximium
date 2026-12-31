// The marks: Ximium's own word, its icon, and the letters of XIM, who make it.
import { useId } from 'preact/hooks'

export const site = 'https://ximworks.com/ximium'

const word =
  'M516 740 317 425 39 20H219L406 317L696 740ZM339 316 533 20H696L390 445ZM374 449 183 740H20L323 320ZM756 740V230H906V740ZM751 162V0H911V162ZM1006 740V230H1153V350H1156V740ZM1349 740V416Q1349 377 1328 358Q1308 340 1271 340Q1239 340 1212 354Q1186 369 1171 396Q1156 422 1156 458L1143 343Q1168 287 1216 254Q1263 220 1330 220Q1410 220 1454 265Q1499 310 1499 378V740ZM1692 740V416Q1692 377 1672 358Q1651 340 1614 340Q1582 340 1556 354Q1529 369 1514 396Q1499 422 1499 458L1476 343Q1501 287 1550 254Q1600 220 1670 220Q1753 220 1798 266Q1842 313 1842 388V740ZM1956 740V230H2036V740ZM1950 114V20H2042V114ZM2342 750Q2292 750 2253 730Q2214 709 2192 672Q2170 634 2170 585V230H2250V564Q2250 622 2278 651Q2307 680 2360 680Q2408 680 2445 658Q2482 636 2504 596Q2525 557 2525 506L2538 627Q2513 684 2460 717Q2407 750 2342 750ZM2530 740V620H2525V230H2605V740ZM2745 740V230H2820V350H2825V740ZM3089 740V402Q3089 344 3063 317Q3037 290 2988 290Q2942 290 2905 312Q2868 334 2846 373Q2825 412 2825 464L2812 343Q2838 286 2890 253Q2942 220 3003 220Q3077 220 3123 264Q3169 307 3169 381V740ZM3433 740V402Q3433 344 3407 317Q3381 290 3332 290Q3286 290 3249 312Q3212 334 3190 373Q3169 412 3169 464L3149 343Q3175 286 3229 253Q3283 220 3345 220Q3419 220 3466 264Q3513 307 3513 381V740Z'

/** "Ximium" as on the website: Xim bold, ium light. Set in Instrument Sans. */
export const Word = ({ height }: { height: number }) => (
  <svg class="mark" viewBox="20 0 3493 750" height={height} role="img" aria-label="Ximium"><path d={word} fill="currentColor" /></svg>
)

export const Xim = ({ height }: { height: number }) => (
  <svg class="mark" viewBox="0 0 600 200" height={height} role="img" aria-label="XIM" fill="none" stroke="currentColor" stroke-width="50"><path d="M32 0l156 200M188 0L32 200M283 0v200M373 200V0M573 200V0M373 0l100 150L573 0" /></svg>
)

/** The app's icon, a switch seen as an X. */
export function Icon({ size }: { size: number }) {
  const cut = useId()
  return (
    <svg class="mark" width={size} height={size} viewBox="0 0 256 256" aria-hidden="true">
      <mask id={cut} maskUnits="userSpaceOnUse" x="0" y="0" width="256" height="256"><rect width="256" height="256" fill="#fff" /><path d="M65 62L191 194" stroke="#000" stroke-width="54" /></mask>
      <rect x="10" y="10" width="236" height="236" rx="52" fill="#fff" stroke="#c4c7cc" stroke-width="4" />
      <g fill="none" stroke-width="32" stroke-linecap="round"><path d="M191 62L65 194" stroke="#17181a" mask={`url(#${cut})`} /><path d="M65 62L191 194" stroke="#ff4f00" /></g>
    </svg>
  )
}
