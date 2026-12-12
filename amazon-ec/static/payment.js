"use strict";
let paymentOrderIds=[];
const byId=id=>document.getElementById(id);
async function quote(coupon=byId("coupon").value){
    const res=await shopAPI("/api/payment-quote","POST",{order_ids:paymentOrderIds,coupon});
    byId("amount-display").textContent="支払金額：¥"+res.amount.toLocaleString();
    byId("quote-note").textContent=res.percent?res.percent+"%割引適用":"割引なし";
    return res;
}
document.addEventListener("DOMContentLoaded",async()=>{
    const raw=new URLSearchParams(location.search).get("orders")||"";
    const ids=raw.split(",");
    byId("pay-btn").disabled=true;
    if(!raw||ids.some(id=>!/^[1-9]\d*$/.test(id))){byId("amount-display").textContent="注文IDが不正です。";return;}
    paymentOrderIds=ids.map(Number);
    if(paymentOrderIds.some(id=>!Number.isSafeInteger(id))||new Set(paymentOrderIds).size!==paymentOrderIds.length)return;
    try{await quote();byId("pay-btn").disabled=false;}catch(e){byId("amount-display").textContent=e.message;}
    byId("quote-btn").onclick=async()=>{try{await quote();byId("pay-btn").disabled=false;}catch(e){byId("quote-note").textContent=e.message;byId("pay-btn").disabled=true;}};
    byId("coupon").oninput=()=>{byId("quote-note").textContent="割引確認を押してください";byId("pay-btn").disabled=true;};
    byId("payment-form").onsubmit=executePayment;
});
async function executePayment(e){
    e.preventDefault();const method=document.querySelector('input[name="method"]:checked');
    if(!method)return;
    byId("pay-btn").disabled=true;
    try{
        const coupon=byId("coupon").value;
        const q=await quote(coupon);
        if(!confirm("¥"+q.amount.toLocaleString()+" を決済しますか？")){byId("pay-btn").disabled=false;return;}
        await shopAPI("/api/payments","POST",{order_ids:paymentOrderIds,method:method.value,coupon});
        location.href="orders.html";
    }catch(err){alert(err.message);byId("pay-btn").disabled=false;}
}
