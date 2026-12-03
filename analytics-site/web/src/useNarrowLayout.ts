import {useSyncExternalStore} from 'react'

// Use the frame's actual viewport, not device detection or the parent width.
// Only render one representation, so accessibility/clipboard targets are not
// duplicated. At desktop widths the original table is unchanged.
const query='(max-width: 767px)'
const subscribe=(listener:()=>void)=>{
 const media=window.matchMedia(query)
 media.addEventListener('change',listener)
 return()=>media.removeEventListener('change',listener)
}
const snapshot=()=>window.matchMedia(query).matches
export function useNarrowLayout(){return useSyncExternalStore(subscribe,snapshot,()=>false)}
