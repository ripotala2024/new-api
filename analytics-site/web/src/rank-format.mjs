// Decimal token units, not binary storage units. Keep raw API values
// available for copy/hover; rounding is strictly presentational.
export function numeric(value) {
 if ((typeof value!=='number'&&typeof value!=='string')||
     (typeof value==='string'&&!value.trim())) return undefined
 const n=Number(value)
 return Number.isFinite(n)?n:undefined
}
const numberFormat=new Intl.NumberFormat('en-US',{maximumFractionDigits:3})
const compactFormat=new Intl.NumberFormat('en-US',{maximumFractionDigits:2,useGrouping:false})
const units=['','K','M','B','T','P','E']
export function exactNumber(value){
 const n=numeric(value)
 if(n===undefined)return '—'
 // If the API supplied an integer string, preserve every digit, even beyond
 // the safe Number range. JSON number precision itself is unchanged.
 if(typeof value==='string'&&/^[+-]?\d+$/.test(value.trim()))return value.trim().replace(/\B(?=(\d{3})+(?!\d))/g,',')
 return numberFormat.format(n)
}
export function compactTokens(value){
 const n=numeric(value)
 if(n===undefined)return '—'
 if(Math.abs(n)<1000)return numberFormat.format(n)
 let scaled=n,i=0
 while(Math.abs(scaled)>=1000&&i<units.length-1){scaled/=1000;i++}
 // Do not render 1000K or 1000M at a rounded unit boundary.
 if(Math.round(Math.abs(scaled)*100)>=100000&&i<units.length-1){scaled/=1000;i++}
 return compactFormat.format(scaled)+units[i]
}
export function percentage(value){
 const n=numeric(value)
 if(n===undefined)return '—'
 const pct=n*100
 return pct>0&&pct<.01?'<0.01%':pct.toFixed(2)+'%'
}
