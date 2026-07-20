package datasource

// RPA 适配器：每个内置站点一段抽取 JS，在目标标签的页面上下文执行，
// 返回 JSON 字符串 {"ok":true,"value":<number>,"raw":"<原始文本>"} 或 {"ok":false,"err":"..."}。
// 抽取逻辑均为 2026-01 连真实容器实测通过的版本；只读 DOM，不导航、不写入。
//
// 币种不由 JS 判定，以站点配置的 rpa_currency 为准（见 pollTarget）。JS 只负责取数值。

// rpaAdapter 描述一个内置 RPA 站点的抽取方式。
type rpaAdapter struct {
	Name    string // 适配器标识，存于 target.SK
	Extract string // 在页面上下文 eval 的 JS 表达式，返回上述 JSON 字符串
}

// rpaAdapters 是内置适配器注册表。新增站点＝在此追加一条 + 实测抽取 JS。
var rpaAdapters = map[string]rpaAdapter{
	// Cloubic：￥充值余额，"充值余额"文案锚点同容器内金额。
	"cloubic": {Name: "cloubic", Extract: `(()=>{let L=null;const w=document.createTreeWalker(document.body,NodeFilter.SHOW_ELEMENT);while(w.nextNode()){const e=w.currentNode;if(e.children.length===0&&e.textContent.trim()==='充值余额'){L=e;break;}}if(!L)return JSON.stringify({ok:false,err:'no-label'});const c=(L.closest('div')&&L.closest('div').parentElement)||L.parentElement;const a=[...c.querySelectorAll('*')].find(e=>e.children.length===0&&/[¥￥$][\d,]+\.?\d*/.test(e.textContent));const m=a&&a.textContent.trim().match(/([¥￥$])\s*([\d,]+\.?\d*)/);return m?JSON.stringify({ok:true,value:parseFloat(m[2].replace(/,/g,'')),raw:a.textContent.trim()}):JSON.stringify({ok:false,err:'no-amt'});})()`},

	// Kimi：真实余额是"余额（￥）"标签同容器的大字号纯数字（无货币符号）。
	"kimi": {Name: "kimi", Extract: `(()=>{let L=null;const w=document.createTreeWalker(document.body,NodeFilter.SHOW_ELEMENT);while(w.nextNode()){const e=w.currentNode;if(e.children.length===0&&/^余额（￥）$|^余额\(￥\)$/.test(e.textContent.trim())){L=e;break;}}if(!L)return JSON.stringify({ok:false,err:'no-label'});let c=L.parentElement;for(let i=0;i<3&&c;i++){const a=[...c.querySelectorAll('*')].find(e=>e.children.length===0&&/^[\d,]+\.\d+$/.test(e.textContent.trim()));if(a)return JSON.stringify({ok:true,value:parseFloat(a.textContent.trim().replace(/,/g,'')),raw:a.textContent.trim()});c=c.parentElement;}return JSON.stringify({ok:false,err:'no-amt'});})()`},

	// DeepSeek：¥当前余额，DOM 顺序首个 ¥x,xxx.xx 节点（挨着"去充值"）。
	"deepseek": {Name: "deepseek", Extract: `(()=>{const a=[...document.querySelectorAll('*')].find(e=>e.children.length===0&&/^¥[\d,]+\.\d+$/.test(e.textContent.trim()));if(!a)return JSON.stringify({ok:false,err:'no-amt'});const m=a.textContent.trim().match(/¥([\d,]+\.?\d*)/);return JSON.stringify({ok:true,value:parseFloat(m[1].replace(/,/g,'')),raw:a.textContent.trim()});})()`},

	// OneBool：$余额，"余额"文案锚点邻近 $ 值。
	"onebool": {Name: "onebool", Extract: `(()=>{let L=null;const w=document.createTreeWalker(document.body,NodeFilter.SHOW_ELEMENT);while(w.nextNode()){const e=w.currentNode;if(e.children.length===0&&e.textContent.trim()==='余额'){L=e;break;}}if(!L)return JSON.stringify({ok:false,err:'no-label'});let c=L.parentElement;for(let i=0;i<3&&c;i++){const a=[...c.querySelectorAll('*')].find(e=>e.children.length===0&&/^\$[\d,]+\.?\d*$/.test(e.textContent.trim()));if(a){const m=a.textContent.trim().match(/\$([\d,]+\.?\d*)/);return JSON.stringify({ok:true,value:parseFloat(m[1].replace(/,/g,'')),raw:a.textContent.trim()});}c=c.parentElement;}return JSON.stringify({ok:false,err:'no-amt'});})()`},

	// ClaudeCN：主余额 $6554.96，text-2xl font-bold 的 $ 节点（金额被拆碎，靠 class 定位）。
	"claudecn": {Name: "claudecn", Extract: `(()=>{const a=[...document.querySelectorAll('*')].find(e=>e.children.length===0&&/text-2xl/.test(e.getAttribute('class')||'')&&/\$\s*[\d,]+\.\d/.test(e.textContent));if(!a)return JSON.stringify({ok:false,err:'no-amt'});const m=a.textContent.trim().match(/\$\s*([\d,]+\.?\d*)/);return JSON.stringify({ok:true,value:parseFloat(m[1].replace(/,/g,'')),raw:a.textContent.trim()});})()`},

	// Krill AI：钱包余额 $127.83，"钱包余额"文案锚点邻近 $ 值。
	"krill": {Name: "krill", Extract: `(()=>{let L=null;const w=document.createTreeWalker(document.body,NodeFilter.SHOW_ELEMENT);while(w.nextNode()){const e=w.currentNode;if(e.children.length===0&&e.textContent.trim()==='钱包余额'){L=e;break;}}if(!L)return JSON.stringify({ok:false,err:'no-label'});let c=L.parentElement;for(let i=0;i<3&&c;i++){const a=[...c.querySelectorAll('*')].find(e=>e.children.length===0&&/^\$[\d,]+\.?\d*$/.test(e.textContent.trim()));if(a){const m=a.textContent.trim().match(/\$([\d,]+\.?\d*)/);return JSON.stringify({ok:true,value:parseFloat(m[1].replace(/,/g,'')),raw:a.textContent.trim()});}c=c.parentElement;}return JSON.stringify({ok:false,err:'no-amt'});})()`},

	// OpenCrow：当前余额 (USD) $103.96，innerText 行锚点（金额被拆碎，取"当前余额"后数行内首个 $ 值）。
	"opencrow": {Name: "opencrow", Extract: `(()=>{const L=(document.body.innerText||'').split('\n').map(s=>s.trim());const i=L.findIndex(l=>/当前余额/.test(l));if(i<0)return JSON.stringify({ok:false,err:'no-label'});for(let j=i;j<i+6&&j<L.length;j++){const m=L[j].match(/\$\s*([\d,]+\.?\d*)/);if(m)return JSON.stringify({ok:true,value:parseFloat(m[1].replace(/,/g,'')),raw:L[j]});}return JSON.stringify({ok:false,err:'no-amt'});})()`},
}

// rpaAdapterNames 返回全部内置适配器名（供前端下拉/校验）。
func rpaAdapterNames() []string {
	names := make([]string, 0, len(rpaAdapters))
	for n := range rpaAdapters {
		names = append(names, n)
	}
	return names
}

// lookupRPAAdapter 按名取适配器，第二返回值表示是否存在。
func lookupRPAAdapter(name string) (rpaAdapter, bool) {
	a, ok := rpaAdapters[name]
	return a, ok
}
