"use strict";(self.webpackChunk_new_api_ops_site_web=self.webpackChunk_new_api_ops_site_web||[]).push([["619"],{8982(e,t,r){r.r(t),r.d(t,{r:()=>x,default:()=>ep,t:()=>y,n:()=>b,BaseTanStackRouterDevtoolsPanel:()=>ep});var i=r(8446),o=r(8333),n=r(7886),a=r(1253),l=r(5520);let s={data:""},d=/(?:([\u0080-\uFFFF\w-%@]+) *:? *([^{;]+?);|([^;}{]*?) *{)|(}\s*)/g,c=/\/\*[^]*?\*\/|  +/g,u=/\n+/g,f=(e,t)=>{let r="",i="",o="";for(let n in e){let a=e[n];"@"==n[0]?"i"==n[1]?r=n+" "+a+";":i+="f"==n[1]?f(a,n):n+"{"+f(a,"k"==n[1]?"":t)+"}":"object"==typeof a?i+=f(a,t?t.replace(/([^,])+/g,e=>n.replace(/([^,]*:\S+\([^)]*\))|([^,])+/g,t=>/&/.test(t)?t.replace(/&/g,e):e?e+" "+t:t)):n):null!=a&&(n="-"==n[1]?n:n.replace(/[A-Z]/g,"-$&").toLowerCase(),o+=f.p?f.p(n,a):n+":"+a+";")}return r+(t&&o?t+"{"+o+"}":o)+i},p={},g=e=>{if("object"==typeof e){let t="";for(let r in e)t+=r+g(e[r]);return t}return e};function v(e){let t,r,i=this||{},o=e.call?e(i.p):e;return((e,t,r,i,o)=>{var n;let a=g(e),l=p[a]||(p[a]=(e=>{let t=0,r=11;for(;t<e.length;)r=101*r+e.charCodeAt(t++)>>>0;return"go"+r})(a));if(!p[l]){let t=a!==e?e:(e=>{let t,r,i=[{}];for(;t=d.exec(e.replace(c,""));)t[4]?i.shift():t[3]?(r=t[3].replace(u," ").trim(),i.unshift(i[0][r]=i[0][r]||{})):i[0][t[1]]=t[2].replace(u," ").trim();return i[0]})(e);p[l]=f(o?{["@keyframes "+l]:t}:t,r?"":"."+l)}let s=r&&p.g;return r&&(p.g=p[l]),n=p[l],s?t.data=t.data.replace(s,n):-1===t.data.indexOf(n)&&(t.data=i?n+t.data:t.data+n),l})(o.unshift?o.raw?(t=[].slice.call(arguments,1),r=i.p,o.reduce((e,i,o)=>{let n=t[o];if(n&&n.call){let e=n(r),t=e&&e.props&&e.props.className||/^go/.test(e)&&e;n=t?"."+t:e&&"object"==typeof e?e.props?"":f(e,""):!1===e?"":e}return e+i+(null==n?"":n)},"")):o.reduce((e,t)=>Object.assign(e,t&&t.call?t(i.p):t),{}):o,(e=>{if("object"==typeof window){let t=(e?e.querySelector("#_goober"):window._goober)||Object.assign(document.createElement("style"),{innerHTML:" ",id:"_goober"});return t.nonce=window.__nonce__,t.parentNode||(e||document.head).appendChild(t),t.firstChild}return e||s})(i.target),i.g,i.o,i.k)}v.bind({g:1}),v.bind({k:1});var h={colors:{inherit:"inherit",current:"currentColor",transparent:"transparent",black:"#000000",white:"#ffffff",neutral:{50:"#f9fafb",100:"#f2f4f7",200:"#eaecf0",300:"#d0d5dd",400:"#98a2b3",500:"#667085",600:"#475467",700:"#344054",800:"#1d2939",900:"#101828"},darkGray:{50:"#525c7a",100:"#49536e",200:"#414962",300:"#394056",400:"#313749",500:"#292e3d",600:"#212530",700:"#191c24",800:"#111318",900:"#0b0d10"},gray:{50:"#f9fafb",100:"#f2f4f7",200:"#eaecf0",300:"#d0d5dd",400:"#98a2b3",500:"#667085",600:"#475467",700:"#344054",800:"#1d2939",900:"#101828"},blue:{25:"#F5FAFF",50:"#EFF8FF",100:"#D1E9FF",200:"#B2DDFF",300:"#84CAFF",400:"#53B1FD",500:"#2E90FA",600:"#1570EF",700:"#175CD3",800:"#1849A9",900:"#194185"},green:{25:"#F6FEF9",50:"#ECFDF3",100:"#D1FADF",200:"#A6F4C5",300:"#6CE9A6",400:"#32D583",500:"#12B76A",600:"#039855",700:"#027A48",800:"#05603A",900:"#054F31"},red:{50:"#fef2f2",100:"#fee2e2",200:"#fecaca",300:"#fca5a5",400:"#f87171",500:"#ef4444",600:"#dc2626",700:"#b91c1c",800:"#991b1b",900:"#7f1d1d",950:"#450a0a"},yellow:{25:"#FFFCF5",50:"#FFFAEB",100:"#FEF0C7",200:"#FEDF89",300:"#FEC84B",400:"#FDB022",500:"#F79009",600:"#DC6803",700:"#B54708",800:"#93370D",900:"#7A2E0E"},purple:{25:"#FAFAFF",50:"#F4F3FF",100:"#EBE9FE",200:"#D9D6FE",300:"#BDB4FE",400:"#9B8AFB",500:"#7A5AF8",600:"#6938EF",700:"#5925DC",800:"#4A1FB8",900:"#3E1C96"},teal:{25:"#F6FEFC",50:"#F0FDF9",100:"#CCFBEF",200:"#99F6E0",300:"#5FE9D0",400:"#2ED3B7",500:"#15B79E",600:"#0E9384",700:"#107569",800:"#125D56",900:"#134E48"},pink:{25:"#fdf2f8",50:"#fce7f3",100:"#fbcfe8",200:"#f9a8d4",300:"#f472b6",400:"#ec4899",500:"#db2777",600:"#be185d",700:"#9d174d",800:"#831843",900:"#500724"},cyan:{25:"#ecfeff",50:"#cffafe",100:"#a5f3fc",200:"#67e8f9",300:"#22d3ee",400:"#06b6d4",500:"#0891b2",600:"#0e7490",700:"#155e75",800:"#164e63",900:"#083344"}},alpha:{100:"ff",90:"e5",80:"cc",70:"b3",60:"99",50:"80",40:"66",30:"4d",20:"33",10:"1a",0:"00"},font:{size:{"2xs":"calc(var(--tsrd-font-size) * 0.625)",xs:"calc(var(--tsrd-font-size) * 0.75)",sm:"calc(var(--tsrd-font-size) * 0.875)",md:"var(--tsrd-font-size)",lg:"calc(var(--tsrd-font-size) * 1.125)",xl:"calc(var(--tsrd-font-size) * 1.25)","2xl":"calc(var(--tsrd-font-size) * 1.5)","3xl":"calc(var(--tsrd-font-size) * 1.875)","4xl":"calc(var(--tsrd-font-size) * 2.25)","5xl":"calc(var(--tsrd-font-size) * 3)","6xl":"calc(var(--tsrd-font-size) * 3.75)","7xl":"calc(var(--tsrd-font-size) * 4.5)","8xl":"calc(var(--tsrd-font-size) * 6)","9xl":"calc(var(--tsrd-font-size) * 8)"},lineHeight:{"3xs":"calc(var(--tsrd-font-size) * 0.75)","2xs":"calc(var(--tsrd-font-size) * 0.875)",xs:"calc(var(--tsrd-font-size) * 1)",sm:"calc(var(--tsrd-font-size) * 1.25)",md:"calc(var(--tsrd-font-size) * 1.5)",lg:"calc(var(--tsrd-font-size) * 1.75)",xl:"calc(var(--tsrd-font-size) * 2)","2xl":"calc(var(--tsrd-font-size) * 2.25)","3xl":"calc(var(--tsrd-font-size) * 2.5)","4xl":"calc(var(--tsrd-font-size) * 2.75)","5xl":"calc(var(--tsrd-font-size) * 3)","6xl":"calc(var(--tsrd-font-size) * 3.25)","7xl":"calc(var(--tsrd-font-size) * 3.5)","8xl":"calc(var(--tsrd-font-size) * 3.75)","9xl":"calc(var(--tsrd-font-size) * 4)"},weight:{thin:"100",extralight:"200",light:"300",normal:"400",medium:"500",semibold:"600",bold:"700",extrabold:"800",black:"900"},fontFamily:{sans:"ui-sans-serif, Inter, system-ui, sans-serif, sans-serif",mono:"ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, 'Liberation Mono', 'Courier New', monospace"}},breakpoints:{xs:"320px",sm:"640px",md:"768px",lg:"1024px",xl:"1280px","2xl":"1536px"},border:{radius:{none:"0px",xs:"calc(var(--tsrd-font-size) * 0.125)",sm:"calc(var(--tsrd-font-size) * 0.25)",md:"calc(var(--tsrd-font-size) * 0.375)",lg:"calc(var(--tsrd-font-size) * 0.5)",xl:"calc(var(--tsrd-font-size) * 0.75)","2xl":"calc(var(--tsrd-font-size) * 1)","3xl":"calc(var(--tsrd-font-size) * 1.5)",full:"9999px"}},size:{0:"0px",.25:"calc(var(--tsrd-font-size) * 0.0625)",.5:"calc(var(--tsrd-font-size) * 0.125)",1:"calc(var(--tsrd-font-size) * 0.25)",1.5:"calc(var(--tsrd-font-size) * 0.375)",2:"calc(var(--tsrd-font-size) * 0.5)",2.5:"calc(var(--tsrd-font-size) * 0.625)",3:"calc(var(--tsrd-font-size) * 0.75)",3.5:"calc(var(--tsrd-font-size) * 0.875)",4:"calc(var(--tsrd-font-size) * 1)",4.5:"calc(var(--tsrd-font-size) * 1.125)",5:"calc(var(--tsrd-font-size) * 1.25)",5.5:"calc(var(--tsrd-font-size) * 1.375)",6:"calc(var(--tsrd-font-size) * 1.5)",6.5:"calc(var(--tsrd-font-size) * 1.625)",7:"calc(var(--tsrd-font-size) * 1.75)",8:"calc(var(--tsrd-font-size) * 2)",9:"calc(var(--tsrd-font-size) * 2.25)",10:"calc(var(--tsrd-font-size) * 2.5)",11:"calc(var(--tsrd-font-size) * 2.75)",12:"calc(var(--tsrd-font-size) * 3)",14:"calc(var(--tsrd-font-size) * 3.5)",16:"calc(var(--tsrd-font-size) * 4)",20:"calc(var(--tsrd-font-size) * 5)",24:"calc(var(--tsrd-font-size) * 6)",28:"calc(var(--tsrd-font-size) * 7)",32:"calc(var(--tsrd-font-size) * 8)",36:"calc(var(--tsrd-font-size) * 9)",40:"calc(var(--tsrd-font-size) * 10)",44:"calc(var(--tsrd-font-size) * 11)",48:"calc(var(--tsrd-font-size) * 12)",52:"calc(var(--tsrd-font-size) * 13)",56:"calc(var(--tsrd-font-size) * 14)",60:"calc(var(--tsrd-font-size) * 15)",64:"calc(var(--tsrd-font-size) * 16)",72:"calc(var(--tsrd-font-size) * 18)",80:"calc(var(--tsrd-font-size) * 20)",96:"calc(var(--tsrd-font-size) * 24)"},shadow:{xs:(e="rgb(0 0 0 / 0.1)")=>"0 1px 2px 0 rgb(0 0 0 / 0.05)",sm:(e="rgb(0 0 0 / 0.1)")=>`0 1px 3px 0 ${e}, 0 1px 2px -1px ${e}`,md:(e="rgb(0 0 0 / 0.1)")=>`0 4px 6px -1px ${e}, 0 2px 4px -2px ${e}`,lg:(e="rgb(0 0 0 / 0.1)")=>`0 10px 15px -3px ${e}, 0 4px 6px -4px ${e}`,xl:(e="rgb(0 0 0 / 0.1)")=>`0 20px 25px -5px ${e}, 0 8px 10px -6px ${e}`,"2xl":(e="rgb(0 0 0 / 0.25)")=>`0 25px 50px -12px ${e}`,inner:(e="rgb(0 0 0 / 0.05)")=>`inset 0 2px 4px 0 ${e}`,none:()=>"none"},zIndices:{hide:-1,auto:"auto",base:0,docked:10,dropdown:1e3,sticky:1100,banner:1200,overlay:1300,modal:1400,popover:1500,skipLink:1600,toast:1700,tooltip:1800}};function x(){let[e]=(0,i.S)((e=>{let{colors:t,font:r,size:i,alpha:o,shadow:n,border:a}=h,{fontFamily:l,lineHeight:s,size:d}=r,c=e?v.bind({target:e}):v;return{devtoolsPanelContainer:c`
      direction: ltr;
      position: fixed;
      bottom: 0;
      right: 0;
      z-index: 99999;
      width: 100%;
      max-height: 90%;
      border-top: 1px solid ${t.gray[700]};
      transform-origin: top;
    `,devtoolsPanelContainerVisibility:e=>c`
        visibility: ${e?"visible":"hidden"};
      `,devtoolsPanelContainerResizing:e=>e()?c`
          transition: none;
        `:c`
        transition: all 0.4s ease;
      `,devtoolsPanelContainerAnimation:(e,t)=>e?c`
          pointer-events: auto;
          transform: translateY(0);
        `:c`
        pointer-events: none;
        transform: translateY(${t}px);
      `,logo:c`
      cursor: pointer;
      display: flex;
      flex-direction: column;
      background-color: transparent;
      border: none;
      font-family: ${l.sans};
      gap: ${h.size[.5]};
      padding: 0px;
      &:hover {
        opacity: 0.7;
      }
      &:focus-visible {
        outline-offset: 4px;
        border-radius: ${a.radius.xs};
        outline: 2px solid ${t.blue[800]};
      }
    `,tanstackLogo:c`
      font-size: ${r.size.md};
      font-weight: ${r.weight.bold};
      line-height: ${r.lineHeight.xs};
      white-space: nowrap;
      color: ${t.gray[300]};
    `,routerLogo:c`
      font-weight: ${r.weight.semibold};
      font-size: ${r.size.xs};
      background: linear-gradient(to right, #84cc16, #10b981);
      background-clip: text;
      -webkit-background-clip: text;
      line-height: 1;
      -webkit-text-fill-color: transparent;
      white-space: nowrap;
    `,devtoolsPanel:c`
      display: flex;
      font-size: ${d.sm};
      font-family: ${l.sans};
      background-color: ${t.darkGray[700]};
      color: ${t.gray[300]};

      @media (max-width: 700px) {
        flex-direction: column;
      }
      @media (max-width: 600px) {
        font-size: ${d.xs};
      }
    `,dragHandle:c`
      position: absolute;
      left: 0;
      top: 0;
      width: 100%;
      height: 4px;
      cursor: row-resize;
      z-index: 100000;
      &:hover {
        background-color: ${t.purple[400]}${o[90]};
      }
    `,firstContainer:c`
      flex: 1 1 500px;
      min-height: 40%;
      max-height: 100%;
      overflow: auto;
      border-right: 1px solid ${t.gray[700]};
      display: flex;
      flex-direction: column;
    `,routerExplorerContainer:c`
      overflow-y: auto;
      flex: 1;
    `,routerExplorer:c`
      padding: ${h.size[2]};
    `,row:c`
      display: flex;
      align-items: center;
      padding: ${h.size[2]} ${h.size[2.5]};
      gap: ${h.size[2.5]};
      border-bottom: ${t.darkGray[500]} 1px solid;
      align-items: center;
    `,detailsHeader:c`
      font-family: ui-sans-serif, Inter, system-ui, sans-serif, sans-serif;
      position: sticky;
      top: 0;
      z-index: 2;
      background-color: ${t.darkGray[600]};
      padding: 0px ${h.size[2]};
      font-weight: ${r.weight.medium};
      font-size: ${r.size.xs};
      min-height: ${h.size[8]};
      line-height: ${r.lineHeight.xs};
      text-align: left;
      display: flex;
      align-items: center;
    `,maskedBadge:c`
      background: ${t.yellow[900]}${o[70]};
      color: ${t.yellow[300]};
      display: inline-block;
      padding: ${h.size[0]} ${h.size[2.5]};
      border-radius: ${a.radius.full};
      font-size: ${r.size.xs};
      font-weight: ${r.weight.normal};
      border: 1px solid ${t.yellow[300]};
    `,maskedLocation:c`
      color: ${t.yellow[300]};
    `,detailsContent:c`
      padding: ${h.size[1.5]} ${h.size[2]};
      display: flex;
      align-items: center;
      justify-content: space-between;
      font-size: ${r.size.xs};
    `,routeMatchesToggle:c`
      display: flex;
      align-items: center;
      border: 1px solid ${t.gray[500]};
      border-radius: ${a.radius.sm};
      overflow: hidden;
    `,routeMatchesToggleBtn:(e,i)=>{let n=[c`
        appearance: none;
        border: none;
        font-size: 12px;
        padding: 4px 8px;
        background: transparent;
        cursor: pointer;
        font-family: ${l.sans};
        font-weight: ${r.weight.medium};
      `];if(e){let e=c`
          background: ${t.darkGray[400]};
          color: ${t.gray[300]};
        `;n.push(e)}else{let e=c`
          color: ${t.gray[500]};
          background: ${t.darkGray[800]}${o[20]};
        `;n.push(e)}return i&&n.push(c`
          border-right: 1px solid ${h.colors.gray[500]};
        `),n},detailsHeaderInfo:c`
      flex: 1;
      justify-content: flex-end;
      display: flex;
      align-items: center;
      font-weight: ${r.weight.normal};
      color: ${t.gray[400]};
    `,matchRow:e=>{let r=[c`
        display: flex;
        border-bottom: 1px solid ${t.darkGray[400]};
        cursor: pointer;
        align-items: center;
        padding: ${i[1]} ${i[2]};
        gap: ${i[2]};
        font-size: ${d.xs};
        color: ${t.gray[300]};
      `];if(e){let e=c`
          background: ${t.darkGray[500]};
        `;r.push(e)}return r},matchIndicator:e=>{let r=[c`
        flex: 0 0 auto;
        width: ${i[3]};
        height: ${i[3]};
        background: ${t[e][900]};
        border: 1px solid ${t[e][500]};
        border-radius: ${a.radius.full};
        transition: all 0.25s ease-out;
        box-sizing: border-box;
      `];if("gray"===e){let e=c`
          background: ${t.gray[700]};
          border-color: ${t.gray[400]};
        `;r.push(e)}return r},matchID:c`
      flex: 1;
      line-height: ${s.xs};
    `,ageTicker:e=>{let r=[c`
        display: flex;
        gap: ${i[1]};
        font-size: ${d.xs};
        color: ${t.gray[400]};
        font-variant-numeric: tabular-nums;
        line-height: ${s.xs};
      `];if(e){let e=c`
          color: ${t.yellow[400]};
        `;r.push(e)}return r},secondContainer:c`
      flex: 1 1 500px;
      min-height: 40%;
      max-height: 100%;
      overflow: auto;
      border-right: 1px solid ${t.gray[700]};
      display: flex;
      flex-direction: column;
    `,thirdContainer:c`
      flex: 1 1 500px;
      overflow: auto;
      display: flex;
      flex-direction: column;
      height: 100%;
      border-right: 1px solid ${t.gray[700]};

      @media (max-width: 700px) {
        border-top: 2px solid ${t.gray[700]};
      }
    `,fourthContainer:c`
      flex: 1 1 500px;
      min-height: 40%;
      max-height: 100%;
      overflow: auto;
      display: flex;
      flex-direction: column;
    `,routesContainer:c`
      overflow-x: auto;
      overflow-y: visible;
    `,routesRowContainer:(e,r)=>{let o=[c`
        display: flex;
        border-bottom: 1px solid ${t.darkGray[400]};
        align-items: center;
        padding: ${i[1]} ${i[2]};
        gap: ${i[2]};
        font-size: ${d.xs};
        color: ${t.gray[300]};
        cursor: ${r?"pointer":"default"};
        line-height: ${s.xs};
      `];if(e){let e=c`
          background: ${t.darkGray[500]};
        `;o.push(e)}return o},routesRow:e=>{let r=[c`
        flex: 1 0 auto;
        display: flex;
        justify-content: space-between;
        align-items: center;
        font-size: ${d.xs};
        line-height: ${s.xs};
      `];if(!e){let e=c`
          color: ${t.gray[400]};
        `;r.push(e)}return r},routesRowInner:c`
      display: 'flex';
      align-items: 'center';
      flex-grow: 1;
      min-width: 0;
    `,routeParamInfo:c`
      color: ${t.gray[400]};
      font-size: ${d.xs};
      line-height: ${s.xs};
    `,nestedRouteRow:e=>c`
        margin-left: ${e?0:i[3.5]};
        border-left: ${e?"":`solid 1px ${t.gray[700]}`};
      `,code:c`
      font-size: ${d.xs};
      line-height: ${s.xs};
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
    `,matchesContainer:c`
      flex: 1 1 auto;
      overflow-y: auto;
    `,cachedMatchesContainer:c`
      flex: 1 1 auto;
      overflow-y: auto;
      max-height: 50%;
    `,historyContainer:c`
      display: flex;
      flex: 1 1 auto;
      overflow-y: auto;
      max-height: 50%;
    `,historyOverflowContainer:c`
      padding: ${i[1]} ${i[2]};
      font-size: ${h.font.size.xs};
    `,maskedBadgeContainer:c`
      flex: 1;
      justify-content: flex-end;
      display: flex;
    `,matchDetails:c`
      display: flex;
      flex-direction: column;
      padding: ${h.size[2]};
      font-size: ${h.font.size.xs};
      color: ${h.colors.gray[300]};
      line-height: ${h.font.lineHeight.sm};
    `,matchStatus:(e,t)=>{let r=t&&"success"===e?"beforeLoad"===t?"purple":"blue":({pending:"yellow",success:"green",error:"red",notFound:"purple",redirected:"gray"})[e];return c`
        display: flex;
        justify-content: center;
        align-items: center;
        height: 40px;
        border-radius: ${h.border.radius.sm};
        font-weight: ${h.font.weight.normal};
        background-color: ${h.colors[r][900]}${h.alpha[90]};
        color: ${h.colors[r][300]};
        border: 1px solid ${h.colors[r][600]};
        margin-bottom: ${h.size[2]};
        transition: all 0.25s ease-out;
      `},matchDetailsInfo:c`
      display: flex;
      justify-content: flex-end;
      flex: 1;
    `,matchDetailsInfoLabel:c`
      display: flex;
    `,mainCloseBtn:c`
      background: ${t.darkGray[700]};
      padding: ${i[1]} ${i[2]} ${i[1]} ${i[1.5]};
      border-radius: ${a.radius.md};
      position: fixed;
      z-index: 99999;
      display: inline-flex;
      width: fit-content;
      cursor: pointer;
      appearance: none;
      border: 0;
      gap: 8px;
      align-items: center;
      border: 1px solid ${t.gray[500]};
      font-size: ${r.size.xs};
      cursor: pointer;
      transition: all 0.25s ease-out;

      &:hover {
        background: ${t.darkGray[500]};
      }
    `,mainCloseBtnPosition:e=>c`
        ${"top-left"===e?`top: ${i[2]}; left: ${i[2]};`:""}
        ${"top-right"===e?`top: ${i[2]}; right: ${i[2]};`:""}
        ${"bottom-left"===e?`bottom: ${i[2]}; left: ${i[2]};`:""}
        ${"bottom-right"===e?`bottom: ${i[2]}; right: ${i[2]};`:""}
      `,mainCloseBtnAnimation:e=>e?c`
        opacity: 0;
        pointer-events: none;
        visibility: hidden;
      `:c`
          opacity: 1;
          pointer-events: auto;
          visibility: visible;
        `,routerLogoCloseButton:c`
      font-weight: ${r.weight.semibold};
      font-size: ${r.size.xs};
      background: linear-gradient(to right, #98f30c, #00f4a3);
      background-clip: text;
      -webkit-background-clip: text;
      line-height: 1;
      -webkit-text-fill-color: transparent;
      white-space: nowrap;
    `,mainCloseBtnDivider:c`
      width: 1px;
      background: ${h.colors.gray[600]};
      height: 100%;
      border-radius: 999999px;
      color: transparent;
    `,mainCloseBtnIconContainer:c`
      position: relative;
      width: ${i[5]};
      height: ${i[5]};
      background: pink;
      border-radius: 999999px;
      overflow: hidden;
    `,mainCloseBtnIconOuter:c`
      width: ${i[5]};
      height: ${i[5]};
      position: absolute;
      top: 50%;
      left: 50%;
      transform: translate(-50%, -50%);
      filter: blur(3px) saturate(1.8) contrast(2);
    `,mainCloseBtnIconInner:c`
      width: ${i[4]};
      height: ${i[4]};
      position: absolute;
      top: 50%;
      left: 50%;
      transform: translate(-50%, -50%);
    `,panelCloseBtn:c`
      position: absolute;
      cursor: pointer;
      z-index: 100001;
      display: flex;
      align-items: center;
      justify-content: center;
      outline: none;
      background-color: ${t.darkGray[700]};
      &:hover {
        background-color: ${t.darkGray[500]};
      }

      top: 0;
      right: ${i[2]};
      transform: translate(0, -100%);
      border-right: ${t.darkGray[300]} 1px solid;
      border-left: ${t.darkGray[300]} 1px solid;
      border-top: ${t.darkGray[300]} 1px solid;
      border-bottom: none;
      border-radius: ${a.radius.sm} ${a.radius.sm} 0px 0px;
      padding: ${i[1]} ${i[1.5]} ${i[.5]} ${i[1.5]};

      &::after {
        content: ' ';
        position: absolute;
        top: 100%;
        left: -${i[2.5]};
        height: ${i[1.5]};
        width: calc(100% + ${i[5]});
      }
    `,panelCloseBtnIcon:c`
      color: ${t.gray[400]};
      width: ${i[2]};
      height: ${i[2]};
    `,navigateButton:c`
      background: none;
      border: none;
      padding: 0 0 0 4px;
      margin: 0;
      color: ${t.gray[400]};
      font-size: ${d.md};
      cursor: pointer;
      line-height: 1;
      vertical-align: middle;
      margin-right: 0.5ch;
      flex-shrink: 0;
      &:hover {
        color: ${t.blue[300]};
      }
    `}})((0,i.O)(i.n)));return e}function b(e,t){let[r,o]=(0,i.S)();return(0,i.y)(()=>{let r=(e=>{try{let t=localStorage.getItem(e);if("string"==typeof t)return JSON.parse(t);return}catch{return}})(e);null==r?o("function"==typeof t?t():t):o(r)}),[r,t=>{o(r=>{let i=t;"function"==typeof t&&(i=t(r));try{localStorage.setItem(e,JSON.stringify(i))}catch{}return i})}]}var m="u"<typeof window;function $(e){return e.isFetching&&"success"===e.status?"beforeLoad"===e.isFetching?"purple":"blue":({pending:"yellow",success:"green",error:"red",notFound:"purple",redirected:"gray"})[e.status]}function y(){let[e,t]=(0,i.S)(!1);return(m?i.y:i.x)(()=>{t(!0)}),e}var w=Symbol.for("tanstack.rsc.stream"),C=Symbol.for("tanstack.rsc.renderable"),k=Symbol.for("tanstack.rsc.slotUsages"),z=e=>("object"==typeof e||"function"==typeof e)&&null!==e&&w in e,S=e=>z(e)?C in e&&!0===e[C]?"renderableValue":"compositeSource":null,F=e=>{if(!z(e))return[];let t=[];if(k in e){let r=e[k];if(Array.isArray(r))for(let e of r){let r=e?.slot;"string"!=typeof r||t.includes(r)||t.push(r)}}return t},D=e=>{if("React element"===e)return"React element";let t=S(e);if("compositeSource"===t){let t=F(e);return t.length>0?`RSC composite source (${t.length} ${1===t.length?"slot":"slots"})`:"RSC composite source"}if("renderableValue"===t)return"RSC renderable value";let r=Object.getOwnPropertyNames(Object(e)),i="bigint"==typeof e?`${e.toString()}n`:e;try{return JSON.stringify(i,r)}catch{return"unable to stringify"}},B=(0,i.p)('<span><svg xmlns=http://www.w3.org/2000/svg width=12 height=12 fill=none viewBox="0 0 24 24"><path stroke=currentColor stroke-linecap=round stroke-linejoin=round stroke-width=2 d="M9 18l6-6-6-6">'),E=(0,i.p)("<div>"),I=(0,i.p)("<button><span>:</span><span>"),A=(0,i.p)("<div><span>slots</span><div>"),T=(0,i.p)("<span>:"),R=(0,i.p)("<span>"),j=(0,i.p)("<button><span> "),M=(0,i.p)("<div><div><button> [<!> ... <!>]"),L=(0,i.p)(`<button><span></span> 🔄 `),O=({expanded:e,style:t={}})=>{var r,n;let a=P();return n=(r=B()).firstChild,(0,i.x)(t=>{var l=a().expander,s=(0,o.$)(a().expanderIcon(e));return l!==t.e&&(0,i.o)(r,t.e=l),s!==t.t&&(0,i.d)(n,"class",t.t=s),t},{e:void 0,t:void 0}),r};function G({value:e,defaultExpanded:t,pageSize:r=100,filterSubEntries:n,...a}){var l,s;let[d,c]=(0,i.S)(!!t),u=()=>c(e=>!e),f=(0,i.b)(()=>typeof e()),p=(0,i.b)(()=>{let r=[],i=e=>{let r=!0===t?{[e.label]:!0}:t?.[e.label];return{...e,value:()=>e.value,defaultExpanded:r}};if(Array.isArray(e())&&2===e().length&&"React element"===e()[0]&&function(e){if(!e||"object"!=typeof e)return!1;let t=Object.getPrototypeOf(e);return t===Object.prototype||null===t}(e()[1])){let t=e();r=[i({label:"0",value:t[0]}),...Object.entries(t[1]).map(([e,t])=>i({label:e,value:t}))]}else Array.isArray(e())?r=e().map((e,t)=>i({label:t.toString(),value:e})):null!==e()&&"object"==typeof e()&&Symbol.iterator in e()&&"function"==typeof e()[Symbol.iterator]?r=Array.from(e(),(e,t)=>i({label:t.toString(),value:e})):"object"==typeof e()&&null!==e()&&(r=Object.entries(e()).map(([e,t])=>i({label:e,value:t})));return n?n(r):r}),g=(0,i.b)(()=>(function(e,t){if(t<1)return[];let r=0,i=[];for(;r<e.length;)i.push(e.slice(r,r+t)),r+=t;return i})(p(),r)),[v,h]=(0,i.S)([]),[x,b]=(0,i.S)(void 0),m=P(),$=()=>{b(e()())},y=t=>(0,i.v)(G,(0,i.T)({value:e,filterSubEntries:n},a,t)),w=(0,i.b)(()=>S(e())),C=(0,i.b)(()=>F(e())),B=(0,i.b)(()=>(e=>{let t=(e=>{if(!z(e)||!(k in e))return[];let t=e[k];return Array.isArray(t)?t.filter(e=>e&&"object"==typeof e&&"string"==typeof e.slot&&(void 0===e.args||Array.isArray(e.args))):[]})(e),r={};for(let e of t){let t=function(e){let t=e.length;for(;t>0&&void 0===e[t-1];)t--;return 0===t||t===e.length?e:e.slice(0,t)}(e.args??[]),i=r[e.slot]??(r[e.slot]={count:0,invocations:[]});i.count++,i.invocations.push(t)}return r})(e())),H=(0,i.b)(()=>"compositeSource"===w()&&C().length>0);return l=E(),(0,i.c)(l,(s=(0,i.l)(()=>null!==w()),()=>{var t,n,l,c,b,k,z,S,F,P,N,_,V;return s()?(0,i.l)(()=>!!H())()?[(l=(n=(t=I()).firstChild).firstChild,c=n.nextSibling,t.$$click=()=>u(),(0,i.c)(t,(0,i.v)(O,{get expanded(){return d()??!1}}),n),(0,i.c)(n,()=>a.label,l),(0,i.c)(c,()=>D(e())),(0,i.x)(e=>{var r=m().expandButton,o=m().compositeComponent;return r!==e.e&&(0,i.o)(t,e.e=r),o!==e.t&&(0,i.o)(c,e.t=o),e},{e:void 0,t:void 0}),t),(0,i.l)(()=>{var e,t,r;return(0,i.l)(()=>!!d())()?(r=(t=(e=A()).firstChild).nextSibling,(0,i.c)(r,()=>C().map(e=>{let t=B()[e];return t?(0,i.v)(G,{label:`${e}:`,value:()=>t.invocations.map(e=>1===e.length?e[0]:e)}):null})),(0,i.x)(o=>{var n=m().rscMetaRow,a=m().rscMetaLabel,l=m().subEntries;return n!==o.e&&(0,i.o)(e,o.e=n),a!==o.t&&(0,i.o)(t,o.t=a),l!==o.a&&(0,i.o)(r,o.a=l),o},{e:void 0,t:void 0,a:void 0}),e):null})]:[(k=(b=T()).firstChild,(0,i.c)(b,()=>a.label,k),b)," ",(z=R(),(0,i.c)(z,()=>D(e())),(0,i.x)(()=>(0,i.o)(z,"compositeSource"===w()?m().compositeComponent:m().renderableComponent)),z)]:(0,i.l)(()=>!!g().length)()?[(P=(F=(S=j()).firstChild).firstChild,S.$$click=()=>u(),(0,i.c)(S,(0,i.v)(O,{get expanded(){return d()??!1}}),F),(0,i.c)(S,()=>a.label,F),(0,i.c)(F,()=>"iterable"===String(f).toLowerCase()?"(Iterable) ":"",P),(0,i.c)(F,()=>p().length,P),(0,i.c)(F,()=>p().length>1?"items":"item",null),(0,i.x)(e=>{var t=m().expandButton,r=m().info;return t!==e.e&&(0,i.o)(S,e.e=t),r!==e.t&&(0,i.o)(F,e.t=r),e},{e:void 0,t:void 0}),S),(0,i.l)(()=>{var e,t;return(0,i.l)(()=>!!d())()?(0,i.l)(()=>1===g().length)()?(e=E(),(0,i.c)(e,()=>p().map((e,t)=>y(e))),(0,i.x)(()=>(0,i.o)(e,m().subEntries)),e):(t=E(),(0,i.c)(t,()=>g().map((e,t)=>{var n,a,l,s,d,c,u;return(c=(d=(s=(l=(a=(n=M()).firstChild).firstChild).firstChild).nextSibling).nextSibling.nextSibling).nextSibling,l.$$click=()=>h(e=>e.includes(t)?e.filter(e=>e!==t):[...e,t]),(0,i.c)(l,(0,i.v)(O,{get expanded(){return v().includes(t)}}),s),(0,i.c)(l,t*r,d),(0,i.c)(l,t*r+r-1,c),(0,i.c)(a,(u=(0,i.l)(()=>!!v().includes(t)),()=>{var t;return u()?(t=E(),(0,i.c)(t,()=>e.map(e=>y(e))),(0,i.x)(()=>(0,i.o)(t,m().subEntries)),t):null}),null),(0,i.x)(e=>{var t=m().entry,r=(0,o.$)(m().labelButton,"labelButton");return t!==e.e&&(0,i.o)(a,e.e=t),r!==e.t&&(0,i.o)(l,e.t=r),e},{e:void 0,t:void 0}),n})),(0,i.x)(()=>(0,i.o)(t,m().subEntries)),t):null})]:(0,i.l)(()=>"function"===f())()?(0,i.v)(G,{get label(){var J,K;return K=(J=L()).firstChild,J.$$click=$,(0,i.c)(K,()=>a.label),(0,i.x)(()=>(0,i.o)(J,m().refreshValueBtn)),J},value:x,defaultExpanded:{}}):[(_=(N=T()).firstChild,(0,i.c)(N,()=>a.label,_),N)," ",(V=R(),(0,i.c)(V,()=>D(e())),(0,i.x)(()=>(0,i.o)(V,m().value)),V)]})),(0,i.x)(()=>(0,i.o)(l,m().entry)),l}function P(){let[e]=(0,i.S)((e=>{let{colors:t,font:r,size:i,border:o}=h,{fontFamily:n,lineHeight:a,size:l}=r,s=e?v.bind({target:e}):v;return{entry:s`
      font-family: ${n.mono};
      font-size: ${l.xs};
      line-height: ${a.sm};
      outline: none;
      word-break: break-word;
    `,labelButton:s`
      cursor: pointer;
      color: inherit;
      font: inherit;
      outline: inherit;
      background: transparent;
      border: none;
      padding: 0;
    `,expander:s`
      display: inline-flex;
      align-items: center;
      justify-content: center;
      width: ${i[3]};
      height: ${i[3]};
      padding-left: 3px;
      box-sizing: content-box;
    `,expanderIcon:e=>e?s`
          transform: rotate(90deg);
          transition: transform 0.1s ease;
        `:s`
        transform: rotate(0deg);
        transition: transform 0.1s ease;
      `,expandButton:s`
      display: flex;
      gap: ${i[1]};
      align-items: center;
      cursor: pointer;
      color: inherit;
      font: inherit;
      outline: inherit;
      background: transparent;
      border: none;
      padding: 0;
    `,value:s`
      color: ${t.purple[400]};
    `,compositeComponent:s`
      display: inline-flex;
      align-items: center;
      padding: 1px ${i[1]};
      border-radius: ${o.radius.full};
      border: 1px solid ${t.darkGray[500]};
      background: ${t.darkGray[700]};
      color: ${t.cyan[300]};
      font-style: normal;
      font-weight: ${r.weight.medium};
    `,renderableComponent:s`
      display: inline-flex;
      align-items: center;
      padding: 1px ${i[1]};
      border-radius: ${o.radius.full};
      border: 1px solid ${t.darkGray[500]};
      background: ${t.darkGray[700]};
      color: ${t.teal[300]};
      font-style: normal;
      font-weight: ${r.weight.medium};
    `,rscMetaRow:s`
      display: flex;
      gap: ${i[1]};
      align-items: flex-start;
      margin-left: calc(${i[3]} + ${i[1]});
      margin-top: ${i[.5]};
      flex-wrap: wrap;
    `,rscMetaLabel:s`
      color: ${t.gray[500]};
      font-size: ${l["2xs"]};
      text-transform: uppercase;
      letter-spacing: 0.06em;
      padding-top: 2px;
    `,rscChipRow:s`
      display: flex;
      gap: ${i[1]};
      flex-wrap: wrap;
    `,rscChip:s`
      display: inline-flex;
      align-items: center;
      gap: ${i[.5]};
      padding: 1px ${i[1]};
      border-radius: ${o.radius.full};
      border: 1px solid ${t.darkGray[500]};
      background: ${t.darkGray[800]};
      color: ${t.gray[200]};
      font-size: ${l["2xs"]};
      line-height: ${a.xs};
    `,rscChipName:s`
      color: ${t.gray[100]};
    `,rscChipMeta:s`
      color: ${t.gray[400]};
      font-size: ${l["2xs"]};
    `,subEntries:s`
      margin-left: ${i[2]};
      padding-left: ${i[2]};
      border-left: 2px solid ${t.darkGray[400]};
    `,info:s`
      color: ${t.gray[500]};
      font-size: ${l["2xs"]};
      padding-left: ${i[1]};
    `,refreshValueBtn:s`
      appearance: none;
      border: 0;
      cursor: pointer;
      background: transparent;
      color: inherit;
      padding: 0;
      font-family: ${n.mono};
      font-size: ${l.xs};
    `}})((0,i.O)(i.n)));return e}(0,i.s)(["click"]);var H=(0,i.p)("<div><div></div><div>/</div><div></div><div>/</div><div>");function N(e){let t=[e/1e3,e/6e4,e/36e5,e/864e5],r=0;for(let e=1;e<t.length&&!(t[e]<1);e++)r=e;return new Intl.NumberFormat(navigator.language,{compactDisplay:"short",notation:"compact",maximumFractionDigits:0}).format(t[r])+["s","min","h","d"][r]}function _({match:e,router:t}){var r,n,a,l;let s=x();if(!e)return null;let d=t().looseRoutesById[e.routeId];if(!d.options.loader)return null;let c=Date.now()-e.updatedAt,u=d.options.staleTime??t().options.defaultStaleTime??0,f=d.options.gcTime??t().options.defaultGcTime??18e5;return l=(a=(n=(r=H()).firstChild).nextSibling.nextSibling).nextSibling.nextSibling,(0,i.c)(n,()=>N(c)),(0,i.c)(a,()=>N(u)),(0,i.c)(l,()=>N(f)),(0,i.x)(()=>(0,i.o)(r,(0,o.$)(s().ageTicker(c>u)))),r}var V=(0,i.p)("<button type=button>➔");function J({to:e,params:t,search:r,router:o}){var n;let a=x();return(n=V()).$$click=i=>{i.stopPropagation(),o().navigate({to:e,params:t,search:r})},(0,i.d)(n,"title",`Navigate to ${e}`),(0,i.x)(()=>(0,i.o)(n,a().navigateButton)),n}(0,i.s)(["click"]);var K=(0,i.p)("<button><div>TANSTACK</div><div>TanStack Router v1"),U=(0,i.p)("<div style=display:flex;align-items:center;width:100%><div style=flex-grow:1;min-width:0>"),Y=(0,i.p)("<code> "),q=(0,i.p)("<code>"),W=(0,i.p)("<div><div role=button><div>"),Z=(0,i.p)("<div>"),Q=(0,i.p)("<div><ul>"),X=(0,i.p)('<div><button><svg xmlns=http://www.w3.org/2000/svg width=10 height=6 fill=none viewBox="0 0 10 6"><path stroke=currentColor stroke-linecap=round stroke-linejoin=round stroke-width=1.667 d="M1 1l4 4 4-4"></path></svg></button><div><div></div><div><div></div></div></div><div><div><div><span>Pathname</span></div><div><code></code></div><div><div><button type=button>Routes</button><button type=button>Matches</button><button type=button>History</button></div><div><div>age / staleTime / gcTime</div></div></div><div>'),ee=(0,i.p)("<div><span>masked"),et=(0,i.p)("<div role=button><div>"),er=(0,i.p)("<li><div>"),ei=(0,i.p)("<li>This panel displays the most recent 15 navigations."),eo=(0,i.p)("<div><div><div>Cached Matches</div><div>age / staleTime / gcTime</div></div><div>"),en=(0,i.p)("<div><div>Match Details</div><div><div><div><div></div></div><div><div>ID:</div><div><code></code></div></div><div><div>State:</div><div></div></div><div><div>Last Updated:</div><div></div></div></div></div><div>Explorer</div><div>"),ea=(0,i.p)("<div>Loader Data"),el=(0,i.p)("<div><div><span>Search Params</span></div><div>"),es=(0,i.p)("<span style=margin-left:0.5rem>"),ed=(0,i.p)('<button type=button aria-label="Copy value to clipboard"style=cursor:pointer>');function ec(e){var t,r,n;let{className:a,...l}=e,s=x();return n=(r=(t=K()).firstChild).nextSibling,(0,i.f)(t,(0,i.T)(l,{get class(){return(0,o.$)(s().logo,a?a():"")}}),!1,!0),(0,i.x)(e=>{var t=s().tanstackLogo,o=s().routerLogo;return t!==e.e&&(0,i.o)(r,e.e=t),o!==e.t&&(0,i.o)(n,e.t=o),e},{e:void 0,t:void 0}),t}function eu(e){var t,r;return r=(t=U()).firstChild,(0,i.c)(t,()=>e.left,r),(0,i.c)(r,()=>e.children),(0,i.c)(t,()=>e.right,null),(0,i.x)(()=>(0,i.o)(t,e.class)),t}function ef({routerState:e,pendingMatches:t,router:r,route:l,isRoot:s,activeId:d,setActiveId:c}){var u,f,p,g;let v=x(),h=(0,i.b)(()=>t().length?t():e().matches),b=(0,i.b)(()=>e().matches.find(e=>e.routeId===l.id)),m=(0,i.b)(()=>{try{if(b()?.params){let e=b()?.params,t=l.path||(0,n.cg)(l.id);if(t.startsWith("$")){let r=t.slice(1);if(e[r])return`(${e[r]})`}}return""}catch(e){return""}}),y=(0,i.b)(()=>{if(s||!l.path)return;let e=Object.assign({},...h().map(e=>e.params)),t=(0,n.xv)({path:l.fullPath,params:e,decoder:r().pathParamsDecoder});return t.isMissingParams?void 0:t.interpolatedPath});return p=(f=(u=W()).firstChild).firstChild,f.$$click=()=>{b()&&c(d()===l.id?"":l.id)},(0,i.c)(f,(0,i.v)(eu,{get class(){return(0,o.$)(v().routesRow(!!b()))},get left(){return(0,i.v)(i.g,{get when(){return y()},children:e=>(0,i.v)(J,{get to(){return e()},router:r})})},get right(){return(0,i.v)(_,{get match(){return b()},router:r})},get children(){var w,C,k;return[(C=(w=Y()).firstChild,(0,i.c)(w,()=>s?a.n:l.path||(0,n.cg)(l.id),C),(0,i.x)(()=>(0,i.o)(w,v().code)),w),(k=q(),(0,i.c)(k,m),(0,i.x)(()=>(0,i.o)(k,v().routeParamInfo)),k)]}}),null),(0,i.c)(u,(g=(0,i.l)(()=>!!l.children?.length),()=>{var o;return g()?(o=Z(),(0,i.c)(o,()=>[...l.children].sort((e,t)=>e.rank-t.rank).map(o=>(0,i.v)(ef,{routerState:e,pendingMatches:t,router:r,route:o,activeId:d,setActiveId:c}))),(0,i.x)(()=>(0,i.o)(o,v().nestedRouteRow(!!s))),o):null}),null),(0,i.x)(e=>{let t;var r,n=`Open match details for ${l.id}`,a=(0,o.$)(v().routesRowContainer(l.id===d(),!!b())),s=(0,o.$)(v().matchIndicator((r=h(),(t=r.find(e=>e.routeId===l.id))?$(t):"gray")));return n!==e.e&&(0,i.d)(f,"aria-label",e.e=n),a!==e.t&&(0,i.o)(f,e.t=a),s!==e.a&&(0,i.o)(p,e.a=s),e},{e:void 0,t:void 0,a:void 0}),u}var ep=function({...e}){var t,r,n,s,d,c,u,f,p,g,v,h,m,y,w,C,k,z,S,F,D,B,E,I,A;let T,R,{isOpen:j=!0,setIsOpen:M,handleDragStart:L,router:O,routerState:P,shadowDOMTarget:H,...N}=e,{onCloseClick:V}=(0,i.r)(),K=x(),{className:U,style:Y,...W}=N,[ed,ep]=b("tanstackRouterDevtoolsActiveTab","routes"),[ev,eh]=b("tanstackRouterDevtoolsActiveRouteId",""),[ex,eb]=(0,i.S)([]),[em,e$]=(0,i.S)(!1);if("subscribe"in O().stores.pendingMatches){let[e,t]=(0,i.S)([]);T=e;let[r,o]=(0,i.S)([]);R=r,(0,i.y)(()=>{let e=O().stores.pendingMatches;t(e.get());let r=e.subscribe(()=>{t(e.get())});(0,i.E)(()=>r.unsubscribe())}),(0,i.y)(()=>{let e=O().stores.cachedMatches;o(e.get());let t=e.subscribe(()=>{o(e.get())});(0,i.E)(()=>t.unsubscribe())})}else T=()=>O().stores.pendingMatches.get(),R=()=>O().stores.cachedMatches.get();(0,i.y)(()=>{let e=P().matches,t=e[e.length-1];if(!t)return;let r=(0,i.D)(()=>ex()),o=r[0],n=o&&o.pathname===t.pathname&&JSON.stringify(o.search??{})===JSON.stringify(t.search??{});o&&n||(r.length>=15&&e$(!0),eb(e=>{let r=[t,...e];return r.splice(15),r}))});let ey=(0,i.b)(()=>[...T(),...P().matches,...R()].find(e=>e.routeId===ev()||e.id===ev())),ew=(0,i.b)(()=>(0,l.xV)(P().location.search)),eC=(0,i.b)(()=>({...O(),state:P()})),ek=(0,i.b)(()=>Object.fromEntries((function(e,t=[e=>e]){return e.map((e,t)=>[e,t]).sort(([e,r],[i,o])=>{for(let r of t){let t=r(e),o=r(i);if(void 0===t){if(void 0===o)continue;return 1}if(t!==o)return t>o?1:-1}return r-o}).map(([e])=>e)})(Object.keys(eC()),["state","routesById","routesByPath","options","manifest"].map(e=>t=>t!==e)).map(e=>[e,eC()[e]]).filter(e=>"function"!=typeof e[1]&&!["stores","basepath","injectedHtml","subscribers","latestLoadPromise","navigateTimeout","resetNextScroll","tempLocationKey","latestLocation","routeTree","history"].includes(e[0])))),ez=(0,i.b)(()=>ey()?.loaderData),eS=(0,i.b)(()=>ey()),eF=(0,i.b)(()=>P().location.search);return n=(r=(t=X()).firstChild).firstChild,u=(c=(d=(s=r.nextSibling).firstChild).nextSibling).firstChild,(g=(p=(f=s.nextSibling).firstChild).firstChild).firstChild,h=(v=g.nextSibling).firstChild,k=(C=(w=(y=(m=v.nextSibling).firstChild).firstChild).nextSibling).nextSibling,z=y.nextSibling,S=m.nextSibling,(0,i.f)(t,(0,i.T)({get class(){return(0,o.$)(K().devtoolsPanel,"TanStackRouterDevtoolsPanel",U?U():"")},get style(){return Y?Y():""}},W),!1,!0),(0,i.c)(t,L?(F=Z(),(0,i.a)(F,"mousedown",L,!0),(0,i.x)(()=>(0,i.o)(F,K().dragHandle)),F):null,r),r.$$click=e=>{M&&M(!1),V(e)},(0,i.c)(d,(0,i.v)(ec,{"aria-hidden":!0,onClick:e=>{M&&M(!1),V(e)}})),(0,i.c)(u,(0,i.v)(G,{label:"Router",value:ek,defaultExpanded:{state:{},context:{},options:{}},filterSubEntries:e=>e.filter(e=>"function"!=typeof e.value())})),(0,i.c)(g,(D=(0,i.l)(()=>!!P().location.maskedLocation),()=>{var e,t;return D()?(t=(e=ee()).firstChild,(0,i.x)(r=>{var o=K().maskedBadgeContainer,n=K().maskedBadge;return o!==r.e&&(0,i.o)(e,r.e=o),n!==r.t&&(0,i.o)(t,r.t=n),r},{e:void 0,t:void 0}),e):null}),null),(0,i.c)(h,()=>P().location.pathname),(0,i.c)(v,(B=(0,i.l)(()=>!!P().location.maskedLocation),()=>{var e;return B()?(e=q(),(0,i.c)(e,()=>P().location.maskedLocation?.pathname),(0,i.x)(()=>(0,i.o)(e,K().maskedLocation)),e):null}),null),w.$$click=()=>{ep("routes")},C.$$click=()=>{ep("matches")},k.$$click=()=>{ep("history")},(0,i.c)(S,(0,i.v)(i._,{get children(){return[(0,i.v)(i.h,{get when(){return"routes"===ed()},get children(){return(0,i.v)(ef,{routerState:P,pendingMatches:T,router:O,get route(){return O().routeTree},isRoot:!0,activeId:ev,setActiveId:eh})}}),(0,i.v)(i.h,{get when(){return"matches"===ed()},get children(){var eD=Z();return(0,i.c)(eD,()=>(T().length?T():P().matches).map((e,t)=>{var r,n;return n=(r=et()).firstChild,r.$$click=()=>eh(ev()===e.id?"":e.id),(0,i.c)(r,(0,i.v)(eu,{get left(){return(0,i.v)(J,{get to(){return e.pathname},get params(){return e.params},get search(){return e.search},router:O})},get right(){return(0,i.v)(_,{match:e,router:O})},get children(){var l=q();return(0,i.c)(l,()=>`${e.routeId===a.n?a.n:e.pathname}`),(0,i.x)(()=>(0,i.o)(l,K().matchID)),l}}),null),(0,i.x)(t=>{var a=`Open match details for ${e.id}`,l=(0,o.$)(K().matchRow(e===ey())),s=(0,o.$)(K().matchIndicator($(e)));return a!==t.e&&(0,i.d)(r,"aria-label",t.e=a),l!==t.t&&(0,i.o)(r,t.t=l),s!==t.a&&(0,i.o)(n,t.a=s),t},{e:void 0,t:void 0,a:void 0}),r})),eD}}),(0,i.v)(i.h,{get when(){return"history"===ed()},get children(){var eB,eE=Q(),eI=eE.firstChild;return(0,i.c)(eI,(0,i.v)(i.m,{get each(){return ex()},children:(e,t)=>{var r,n;return n=(r=er()).firstChild,(0,i.c)(r,(0,i.v)(eu,{get left(){return(0,i.v)(J,{get to(){return e.pathname},get params(){return e.params},get search(){return e.search},router:O})},get right(){return(0,i.v)(_,{match:e,router:O})},get children(){var l=q();return(0,i.c)(l,()=>`${e.routeId===a.n?a.n:e.pathname}`),(0,i.x)(()=>(0,i.o)(l,K().matchID)),l}}),null),(0,i.x)(a=>{var l=(0,o.$)(K().matchRow(e===ey())),s=(0,o.$)(K().matchIndicator(0===t()?"green":"gray"));return l!==a.e&&(0,i.o)(r,a.e=l),s!==a.t&&(0,i.o)(n,a.t=s),a},{e:void 0,t:void 0}),r}}),null),(0,i.c)(eI,(eB=(0,i.l)(()=>!!em()),()=>{var e;return eB()?(e=ei(),(0,i.x)(()=>(0,i.o)(e,K().historyOverflowContainer)),e):null}),null),eE}})]}})),(0,i.c)(f,(E=(0,i.l)(()=>!!R().length),()=>{var e,t,r,n;return E()?(r=(t=(e=eo()).firstChild).firstChild.nextSibling,n=t.nextSibling,(0,i.c)(n,()=>R().map(e=>{var t,r;return r=(t=et()).firstChild,t.$$click=()=>eh(ev()===e.id?"":e.id),(0,i.c)(t,(0,i.v)(eu,{get left(){return(0,i.v)(J,{get to(){return e.pathname},get params(){return e.params},get search(){return e.search},router:O})},get right(){return(0,i.v)(_,{match:e,router:O})},get children(){var n=q();return(0,i.c)(n,()=>`${e.id}`),(0,i.x)(()=>(0,i.o)(n,K().matchID)),n}}),null),(0,i.x)(n=>{var a=`Open match details for ${e.id}`,l=(0,o.$)(K().matchRow(e===ey())),s=(0,o.$)(K().matchIndicator($(e)));return a!==n.e&&(0,i.d)(t,"aria-label",n.e=a),l!==n.t&&(0,i.o)(t,n.t=l),s!==n.a&&(0,i.o)(r,n.a=s),n},{e:void 0,t:void 0,a:void 0}),t})),(0,i.x)(o=>{var n=K().cachedMatchesContainer,a=K().detailsHeader,l=K().detailsHeaderInfo;return n!==o.e&&(0,i.o)(e,o.e=n),a!==o.t&&(0,i.o)(t,o.t=a),l!==o.a&&(0,i.o)(r,o.a=l),o},{e:void 0,t:void 0,a:void 0}),e):null}),null),(0,i.c)(t,(I=(0,i.l)(()=>!!(ey()&&ey()?.status)),()=>{var e,t,r,o,n,a,l,s,d,c,u,f,p,g,v,h,x,b,m;return I()?(a=(n=(o=(r=(t=(e=en()).firstChild).nextSibling).firstChild).firstChild).firstChild,d=(s=(l=n.nextSibling).firstChild.nextSibling).firstChild,u=(c=l.nextSibling).firstChild.nextSibling,p=(f=c.nextSibling).firstChild.nextSibling,v=(g=r.nextSibling).nextSibling,(0,i.c)(a,(h=(0,i.l)(()=>!!(ey()?.status==="success"&&ey()?.isFetching)),()=>h()?"fetching":ey()?.status)),(0,i.c)(d,()=>ey()?.id),(0,i.c)(u,(x=(0,i.l)(()=>!!T().find(e=>e.id===ey()?.id)),()=>x()?"Pending":P().matches.find(e=>e.id===ey()?.id)?"Active":"Cached")),(0,i.c)(p,(b=(0,i.l)(()=>!!ey()?.updatedAt),()=>b()?new Date(ey()?.updatedAt).toLocaleTimeString():"N/A")),(0,i.c)(e,(m=(0,i.l)(()=>!!ez()),()=>{var e,t;return m()?[(e=ea(),(0,i.x)(()=>(0,i.o)(e,K().detailsHeader)),e),(t=Z(),(0,i.c)(t,(0,i.v)(G,{label:"loaderData",value:ez,defaultExpanded:{}})),(0,i.x)(()=>(0,i.o)(t,K().detailsContent)),t)]:null}),g),(0,i.c)(v,(0,i.v)(G,{label:"Match",value:eS,defaultExpanded:{}})),(0,i.x)(r=>{var a=K().thirdContainer,d=K().detailsHeader,h=K().matchDetails,x=K().matchStatus(ey()?.status,ey()?.isFetching),b=K().matchDetailsInfoLabel,m=K().matchDetailsInfo,$=K().matchDetailsInfoLabel,y=K().matchDetailsInfo,w=K().matchDetailsInfoLabel,C=K().matchDetailsInfo,k=K().detailsHeader,z=K().detailsContent;return a!==r.e&&(0,i.o)(e,r.e=a),d!==r.t&&(0,i.o)(t,r.t=d),h!==r.a&&(0,i.o)(o,r.a=h),x!==r.o&&(0,i.o)(n,r.o=x),b!==r.i&&(0,i.o)(l,r.i=b),m!==r.n&&(0,i.o)(s,r.n=m),$!==r.s&&(0,i.o)(c,r.s=$),y!==r.h&&(0,i.o)(u,r.h=y),w!==r.r&&(0,i.o)(f,r.r=w),C!==r.d&&(0,i.o)(p,r.d=C),k!==r.l&&(0,i.o)(g,r.l=k),z!==r.u&&(0,i.o)(v,r.u=z),r},{e:void 0,t:void 0,a:void 0,o:void 0,i:void 0,n:void 0,s:void 0,h:void 0,r:void 0,d:void 0,l:void 0,u:void 0}),e):null}),null),(0,i.c)(t,(A=(0,i.l)(()=>!!ew()),()=>{var e,t,r,o;return A()?((t=(e=el()).firstChild).firstChild,r=t.nextSibling,(0,i.c)(t,"u">typeof navigator?(o=es(),(0,i.c)(o,(0,i.v)(eg,{getValue:()=>JSON.stringify(P().location.search)})),o):null,null),(0,i.c)(r,(0,i.v)(G,{value:eF,get defaultExpanded(){return Object.keys(P().location.search).reduce((e,t)=>(e[t]={},e),{})}})),(0,i.x)(o=>{var n=K().fourthContainer,a=K().detailsHeader,l=K().detailsContent;return n!==o.e&&(0,i.o)(e,o.e=n),a!==o.t&&(0,i.o)(t,o.t=a),l!==o.a&&(0,i.o)(r,o.a=l),o},{e:void 0,t:void 0,a:void 0}),e):null}),null),(0,i.x)(e=>{var t=K().panelCloseBtn,a=K().panelCloseBtnIcon,l=K().firstContainer,h=K().row,x=K().routerExplorerContainer,b=K().routerExplorer,$=K().secondContainer,F=K().matchesContainer,D=K().detailsHeader,B=K().detailsContent,E=K().detailsHeader,I=K().routeMatchesToggle,A="routes"===ed(),T=(0,o.$)(K().routeMatchesToggleBtn("routes"===ed(),!0)),R="matches"===ed(),j=(0,o.$)(K().routeMatchesToggleBtn("matches"===ed(),!0)),M="history"===ed(),L=(0,o.$)(K().routeMatchesToggleBtn("history"===ed(),!1)),O=K().detailsHeaderInfo,G=(0,o.$)(K().routesContainer);return t!==e.e&&(0,i.o)(r,e.e=t),a!==e.t&&(0,i.d)(n,"class",e.t=a),l!==e.a&&(0,i.o)(s,e.a=l),h!==e.o&&(0,i.o)(d,e.o=h),x!==e.i&&(0,i.o)(c,e.i=x),b!==e.n&&(0,i.o)(u,e.n=b),$!==e.s&&(0,i.o)(f,e.s=$),F!==e.h&&(0,i.o)(p,e.h=F),D!==e.r&&(0,i.o)(g,e.r=D),B!==e.d&&(0,i.o)(v,e.d=B),E!==e.l&&(0,i.o)(m,e.l=E),I!==e.u&&(0,i.o)(y,e.u=I),A!==e.c&&(w.disabled=e.c=A),T!==e.w&&(0,i.o)(w,e.w=T),R!==e.m&&(C.disabled=e.m=R),j!==e.f&&(0,i.o)(C,e.f=j),M!==e.y&&(k.disabled=e.y=M),L!==e.g&&(0,i.o)(k,e.g=L),O!==e.p&&(0,i.o)(z,e.p=O),G!==e.b&&(0,i.o)(S,e.b=G),e},{e:void 0,t:void 0,a:void 0,o:void 0,i:void 0,n:void 0,s:void 0,h:void 0,r:void 0,d:void 0,l:void 0,u:void 0,c:void 0,w:void 0,m:void 0,f:void 0,y:void 0,g:void 0,p:void 0,b:void 0}),t};function eg({getValue:e}){var t;let[r,o]=(0,i.S)(!1),n=null,a=async()=>{if("u"<typeof navigator||!navigator.clipboard?.writeText)return void console.warn("TanStack Router Devtools: Clipboard API unavailable");try{let t=e();await navigator.clipboard.writeText(t),o(!0),n&&clearTimeout(n),n=setTimeout(()=>o(!1),2500)}catch(e){console.error("TanStack Router Devtools: Failed to copy",e)}};return(0,i.E)(()=>{n&&clearTimeout(n)}),(t=ed()).$$click=a,(0,i.c)(t,()=>r()?"✅":"\uD83D\uDCCB"),(0,i.x)(()=>(0,i.d)(t,"title",r()?"Copied!":"Copy")),t}(0,i.s)(["click","mousedown"])},8333(e,t,r){r.d(t,{$:()=>i});function i(){for(var e,t,r=0,i="",o=arguments.length;r<o;r++)(e=arguments[r])&&(t=function e(t){var r,i,o="";if("string"==typeof t||"number"==typeof t)o+=t;else if("object"==typeof t)if(Array.isArray(t)){var n=t.length;for(r=0;r<n;r++)t[r]&&(i=e(t[r]))&&(o&&(o+=" "),o+=i)}else for(i in t)t[i]&&(o&&(o+=" "),o+=i);return o}(e))&&(i&&(i+=" "),i+=t);return i}}}]);