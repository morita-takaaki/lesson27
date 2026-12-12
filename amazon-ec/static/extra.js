"use strict";
// 共通：ログイン確認、本人の配送先、ゲストカートの移行。
async function shopAPI(path, method="GET", data) {
    const options={method,credentials:"same-origin"};
    if(data!==undefined){options.headers={"Content-Type":"application/json"};options.body=JSON.stringify(data);}
    const res=await fetch(path,options);
    if(!res.ok) throw new Error((await res.text()).trim() || "処理に失敗しました");
    return res.json();
}
async function shopUser(){
    const r=await fetch("/api/me",{credentials:"same-origin",cache:"no-store"});
    if(r.status===401) return null;
    if(!r.ok) throw new Error("ログイン状態確認失敗");
    return r.json();
}
function guestCart(){
    try {const v=JSON.parse(localStorage.getItem("cart")||"[]");return Array.isArray(v)?v:[];}catch{return [];}
}
async function importGuestCart(){
    const cart=guestCart().filter(x=>Number.isSafeInteger(x.id)&&x.id>0&&Number.isSafeInteger(x.quantity)&&x.quantity>0&&x.quantity<=1000000000);
    if(cart.length){
        await shopAPI("/api/cart","POST",{action:"merge",items:cart.map(x=>({product_id:x.id,quantity:x.quantity}))});
        localStorage.removeItem("cart");
    }
}
function shopEl(tag,text){
    const el=document.createElement(tag);
    if(text!==undefined) el.textContent=text;
    return el;
}
function shopLink(id,name){
    const a=shopEl("a",name);a.href="detail.html?id="+encodeURIComponent(id);return a;
}
async function fillAddresses(id){
    const el=document.getElementById(id);if(!el)return;
    el.replaceChildren(new Option("配送先未指定（従来の注文）","0"));
    if(await shopUser()){
        for(const a of await shopAPI("/api/addresses"))el.add(new Option(a.label+"："+a.address,String(a.id)));
    }
}
function addressValue(id){return Number(document.getElementById(id)?.value||0);}
function recentIds(){try{const v=JSON.parse(localStorage.getItem("recent-products")||"[]");return Array.isArray(v)?v.filter(Number.isSafeInteger).slice(0,5):[];}catch{return [];}}
function rememberProduct(id){try{localStorage.setItem("recent-products",JSON.stringify([id,...recentIds().filter(x=>x!==id)].slice(0,5)));}catch{}}
