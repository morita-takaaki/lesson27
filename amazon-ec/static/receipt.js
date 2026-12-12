"use strict";
document.addEventListener("DOMContentLoaded",async()=>{
    const id=new URLSearchParams(location.search).get("id");
    const status=document.getElementById("receipt-status");
    try{
        const r=await shopAPI("/api/receipt?id="+encodeURIComponent(id||""));
        const dl=document.getElementById("receipt-data");
        for(const [key,value] of [["注文番号",r.group_id],["明細ID",r.id],["商品",r.name],["決済記録日時",r.created_at],["支払方法",({credit:"クレジットカード",bank:"銀行振込",cod:"代金引換"})[r.method]||r.method],["クーポン",r.coupon||"なし"],["領収金額","¥"+r.amount.toLocaleString()]]){
            dl.append(shopEl("dt",key),shopEl("dd",String(value)));
        }
        const print=document.getElementById("print-btn");print.hidden=false;print.onclick=()=>window.print();
    }catch(e){status.textContent=e.message;}
});
