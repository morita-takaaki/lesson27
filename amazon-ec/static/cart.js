"use strict";
let cartUser=null,cart=[],cartReady=false;
const byId=id=>document.getElementById(id);
document.addEventListener("DOMContentLoaded",async()=>{
    byId("checkout-btn").disabled=true;
    try{cartUser=await shopUser();if(cartUser)await importGuestCart();await fillAddresses("address-select");await loadCart();cartReady=true;}
    catch(e){byId("cart-total").textContent=e.message;}
    byId("checkout-btn").disabled=!cartReady||!cart.length;
    byId("checkout-btn").onclick=checkoutCart;
});
async function loadCart(){
    cart=cartUser?await shopAPI("/api/cart"):guestCart();
    displayCart();
}
function displayCart(){
    const body=byId("cart-items");body.replaceChildren();let total=0;
    for(const item of cart){
        const row=shopEl("tr"),qty=shopEl("input");qty.type="number";qty.min=1;qty.step=1;qty.value=item.quantity;qty.style.width="70px";
        if(cartUser)qty.max=item.stock;
        for(const value of [item.name,"¥"+item.price.toLocaleString(),qty,"¥"+(item.price*item.quantity).toLocaleString()]){
            const td=shopEl("td");if(typeof value==="string")td.textContent=value;else td.append(value);row.append(td);
        }
        total+=item.price*item.quantity;
        const td=shopEl("td"),save=shopEl("button","数量変更"),remove=shopEl("button","削除");
        save.onclick=()=>{if(Number(qty.value)<1||!qty.checkValidity()){alert("数量を確認してください");return;}changeCart(item.id,Number(qty.value));};remove.onclick=()=>changeCart(item.id,0);
        td.append(save,remove);row.append(td);body.append(row);
        if(cartUser&&(!item.is_active||item.quantity>item.stock))td.append(shopEl("p","非公開または在庫不足。数量変更・削除してください。"));
    }
    if(!cart.length){const row=shopEl("tr"),td=shopEl("td","カートに商品が入っていません。");td.colSpan=5;row.append(td);body.append(row);}
    byId("cart-total").textContent="合計: ¥"+total.toLocaleString();
    byId("checkout-btn").disabled=!cart.length;
}
async function changeCart(id,quantity){
    if(!Number.isSafeInteger(quantity)||quantity<0||quantity>1000000000){alert("数量が不正です");return;}
    try{
        if(cartUser)await shopAPI("/api/cart","POST",{action:"set",items:[{product_id:id,quantity}]});
        else{const next=guestCart().filter(p=>quantity!==0||p.id!==id).map(p=>p.id===id?{...p,quantity}:p);localStorage.setItem("cart",JSON.stringify(next));}
        await loadCart();
    }catch(e){alert(e.message);}
}
async function checkoutCart(){
    if(!cartReady||!cart.length)return;
    if(!cartUser){alert("注文するにはログインしてください。ゲストカートはログイン後に引き継ぎます。");location.href="login.html";return;}
    byId("checkout-btn").disabled=true;
    try{
        const data=await shopAPI("/api/cart/checkout","POST",{address_id:addressValue("address-select")});
        location.href="payment.html?orders="+data.ids.join(",");
    }catch(e){alert(e.message);await loadCart().catch(()=>{});byId("checkout-btn").disabled=!cart.length;}
}
