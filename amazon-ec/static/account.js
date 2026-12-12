"use strict";
const $=id=>document.getElementById(id);
function resetAddress(){$("address-form").reset();$("address-id").value="";}
async function loadAccount(){
    const [addresses,wishes,notices]=await Promise.all([shopAPI("/api/addresses"),shopAPI("/api/wishlist"),shopAPI("/api/notices")]);
    $("address-list").replaceChildren();$("wishlist").replaceChildren();$("notices").replaceChildren();
    for(const a of addresses){
        const li=shopEl("li",a.label+"："+a.address+" ");
        const edit=shopEl("button","変更"),del=shopEl("button","削除");
        edit.onclick=()=>{$("address-id").value=a.id;$("address-label").value=a.label;$("address-text").value=a.address;};
        del.onclick=async()=>{if(!confirm("削除しますか？"))return;try{await shopAPI("/api/addresses","DELETE",{id:a.id});resetAddress();await loadAccount();}catch(e){alert(e.message);}};
        li.append(edit,del);$("address-list").append(li);
    }
    for(const p of wishes){
        const li=shopEl("li");
        li.append(p.is_active?shopLink(p.id,p.name):shopEl("span",p.name+"（非公開）")," ¥"+p.price.toLocaleString()+" ");
        const del=shopEl("button","解除");del.onclick=async()=>{try{await shopAPI("/api/wishlist","DELETE",{product_id:p.id});await loadAccount();}catch(e){alert(e.message);}};
        li.append(del);$("wishlist").append(li);
    }
    for(const n of notices)$("notices").append(shopEl("li",n.created_at+"　"+n.message));
    for(const id of ["address-list","wishlist","notices"])if(!$(id).children.length)$(id).append(shopEl("li","登録はありません。"));
}
document.addEventListener("DOMContentLoaded",async()=>{
    try{const user=await shopUser();if(!user){$("account-status").append(shopEl("span","ログインしてください。 "));const a=shopEl("a","ログイン");a.href="login.html";$("account-status").append(a);return;}
    $("account-status").textContent=user.username+" さん";await loadAccount();$("account-panel").hidden=false;
    $("clear-address").onclick=resetAddress;
    $("address-form").onsubmit=async e=>{e.preventDefault();const id=Number($("address-id").value||0);try{await shopAPI("/api/addresses",id?"PUT":"POST",{id,label:$("address-label").value,address:$("address-text").value});resetAddress();await loadAccount();}catch(err){alert(err.message);}};
    }catch(e){$("account-status").textContent=e.message;}
});
