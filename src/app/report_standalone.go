package main

// The small, self-contained reports share presentation and native navigation.
// Their policies forbid scripts (except the runbooks' existing hashed script).
// Filters enhance only supporting browsers and never remove data from print.
const vmReportStylesheet = `
:root{--navy:#122c45;--teal:#08796f;--slate:#486078;--line:#d6e1ea;--mist:#f1f6fa;accent-color:var(--teal)}
*{box-sizing:border-box}
body{margin:0;color:var(--navy);background:var(--mist);font:14px/1.5 "Segoe UI",Arial,sans-serif;overflow-wrap:anywhere;font-variant-numeric:tabular-nums}
main{max-width:1440px;margin:auto;padding:clamp(12px,2.5vw,36px)}
header{background:var(--navy);padding:20px 24px;border-radius:14px;color:white;border-left:5px solid #35b6a6}
.eyebrow{font-weight:700;font-size:11px;text-transform:uppercase;letter-spacing:.14em;color:#8de0d5}
h1,h2,h3{line-height:1.25;letter-spacing:-.02em;break-after:avoid}
h1{font-size:clamp(22px,2.2vw,30px);margin:6px 0}
h2{font-size:19px;margin:24px 0 10px}
h3{font-size:16px;margin:18px 0 6px}
h2 .chip{margin-right:8px;vertical-align:middle}
.sub,.muted,.foot,.note{color:var(--slate)}
header .sub{font-size:13px;color:#d9e7f2;margin:0}
.foot,.note{font-size:13px}
p.note,main>.note{border-left:3px solid var(--teal);background:white;padding:10px 14px;margin:14px 0}
a{color:var(--teal);font-weight:600;text-underline-offset:3px}
a:focus-visible,input:focus-visible,button:focus-visible,.scroll:focus-visible{outline:3px solid #1768b4;outline-offset:2px}
[id]{scroll-margin-top:14px}
h2:target,section:target>h2{color:var(--teal);text-decoration:underline;text-underline-offset:4px}
nav{display:flex;flex-wrap:wrap;align-items:center;gap:6px;margin:12px 0 16px}
nav a,nav label,.back,.tools button{font:600 13px/1.4 "Segoe UI",Arial,sans-serif;padding:7px 12px;background:white;border:1px solid var(--line);border-radius:8px;cursor:pointer;text-decoration:none;color:var(--teal)}
nav a:hover,nav label:hover,.back:hover,.tools button:hover{background:#e4f5f2;border-color:#80c5bd}
nav label{display:none;align-items:center;gap:7px;color:var(--slate)}
nav input{margin:0;width:15px;height:15px}
.back{display:inline-block;margin:12px 0}
.cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,145px),1fr));gap:10px;margin:16px 0}
.card,.vm,.tools{background:white;border:1px solid var(--line);border-radius:12px;padding:14px 16px;margin:10px 0}
.card{color:var(--slate);font-size:13px;margin:0;border-top:3px solid var(--teal);break-inside:avoid}
.card b{font-size:23px;color:var(--navy);display:block;line-height:1.25;margin-bottom:4px}
.card.bad{border-top-color:#b23d42}.card.warn{border-top-color:#c6821a}.card.live{border-top-color:#3072bb}
.scroll{overflow-x:auto;border-radius:10px;margin:8px 0 16px}
table{border:1px solid var(--line);border-radius:10px;border-spacing:0;background:white;width:100%;margin:8px 0 16px;font-size:13px}
.scroll table{margin:0}
th,td{vertical-align:top;text-align:left;padding:10px 12px}
th{background:#e4edf4;color:#2d4860;font-weight:600;font-size:12px}
tr:first-child th:first-child{border-top-left-radius:9px}
tr:first-child th:last-child{border-top-right-radius:9px}
tr+tr>*{border-top:1px solid #e4ecf2}
tbody tr:nth-child(even) td{background:#f8fbfd}
.summary{table-layout:fixed}.summary th:first-child{width:20%}
td:first-child{font-weight:600}td .muted,td.note{font-weight:400}
td.num{text-align:right}
code{font:12px/1.5 Consolas,monospace}
.chip,.verdict{display:inline-block;padding:2px 9px;border-radius:12px;background:#e7edf2;color:var(--slate);font:600 12px/1.5 "Segoe UI",Arial,sans-serif}
.verdict{font-weight:700;letter-spacing:.05em;padding:6px 12px}
.pass,.good,.ready,.added{background:#daf4ed;color:#006656}
.fail,.bad,.blocker,.blocked,.removed{background:#ffe5e5;color:#962834}
.warn,.warning,.review,.changed{background:#fff0cd;color:#7a4d00}
.live,.info,.expected{background:#e2efff;color:#1a5195}
ul,ol{margin:4px 0 8px;padding-left:20px}
li{margin:2px 0}
.grid2{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,300px),1fr));gap:0 20px}
.filter-empty{display:none}
@media screen{
 th{overflow-wrap:normal}
 tbody tr:hover td{background:#e7f6f3}
 @supports selector(main:has(input:checked)){
  main:has(tr.quiet) .filter,nav .compact{display:inline-flex}
  nav label:has(:checked){background:#ddf5ef;border-color:#83c7bc;color:#006656}
  main:has(#compact:checked) :is(th,td){padding:4px 8px;font-size:12px}
  main:has(#focus:checked) tr.quiet{display:none}
  main:has(#focus:checked) table:not(:has(tbody tr:not(.quiet)))+.filter-empty{display:block;padding:10px 12px;background:white;color:var(--slate);margin:0}
 }
}
@media screen and (max-width:700px){
 header{padding:16px}
 .scroll table{min-width:650px}
 .summary th:first-child{width:95px}
 th,td{padding:8px}
 .cards{gap:7px;grid-template-columns:repeat(2,minmax(0,1fr))}
 .card{padding:10px}
 .card:last-child:nth-child(odd){grid-column:1/-1}
}
@media print{
 body,header{color:#122c45;background:white}
 body,table,th,td,code,.note,.foot,.chip{font-size:9pt}
 main{padding:0;max-width:none}
 header{border:1px solid #a8bac8;border-left:4px solid #08796f;padding:10px 14px}
 header .sub,.eyebrow{color:#486078}
 h1{font-size:17pt}h2{font-size:13pt}
 nav,.back,.tools{display:none!important}
 .scroll{overflow:visible}
 table{table-layout:fixed}
 th,td{padding:4px}
 tr,.steps li{break-inside:avoid}
 .cards{grid-template-columns:repeat(3,1fr)}
 .card{padding:8px}
 .card b{font-size:14pt}
 .grid2{display:block}
 a{color:inherit;text-decoration:none}
 .chip,.card,th,input{-webkit-print-color-adjust:exact;print-color-adjust:exact}
}
`

const reportDensityControl = `<label class="compact"><input id="compact" type="checkbox">Compact rows</label>`
const reportBackLink = `<a class="back" href="#start">Back to top</a>`

const vmRunbookStyle = `
.vm>h3{margin:0 0 6px}
.steps{list-style:none;padding:0}
.steps label{display:flex;gap:9px;cursor:pointer;padding:4px;border-radius:6px}
.steps label:hover{background:#e6f6f3}
.steps input{margin:2px 0 0;flex:none;width:17px;height:17px}
.steps li.done span{color:var(--slate)}
.progress{font-size:12px;font-weight:600;color:var(--slate)}
.progress.complete{color:var(--teal)}
h2 .progress,h3 .progress{margin-left:6px;letter-spacing:normal}
.tools:not([hidden]){display:flex;flex-wrap:wrap;align-items:center;gap:8px}
.tools span{flex:1 1 300px}
.tools #printRunbook{background:var(--teal);color:white}
@media screen and (max-width:700px){
 .scroll .summary{min-width:0}
 .summary,.summary tbody,.summary tr,.summary td{display:block}
 .summary thead{position:absolute;clip-path:inset(50%);width:1px;height:1px;overflow:hidden}
 .summary td:first-child{background:#e4edf4}
 .summary td+td{border:0}
 .summary td+td::before{display:block;font-size:12px;font-weight:600;color:var(--teal);content:"What runs there"}
 .summary td:last-child::before{content:"What it needs"}
}
@media screen{
 @supports selector(main:has(input:checked)){
  main:has(.step) .pending{display:inline-flex}
  main:has(#pending:checked) .steps li:has(input:checked){display:none}
  main:has(#pending:checked) .steps:has(input):not(:has(input:not(:checked)))::before{content:"All steps complete";color:var(--teal);font-weight:600}
 }
}
`
