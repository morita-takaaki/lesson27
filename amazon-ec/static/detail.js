let currentProduct = null;

document.addEventListener("DOMContentLoaded", () => {
    const urlParams = new URLSearchParams(window.location.search);
    const productId = urlParams.get("id");

    if (!productId) {
        alert("商品IDが指定されていません。");
        window.location.href = "index.html";
        return;
    }

    // 商品情報の取得と表示
    fetch(`/api/product?id=${productId}`)
        .then(response => {
            if (!response.ok) {
                throw new Error("商品情報の取得に失敗しました。");
            }
            return response.json();
        })
        .then(product => {
            currentProduct = product;
            rememberProduct(product.id);
            document.getElementById("product-category").textContent="カテゴリ："+(product.category||"未分類");
            document.getElementById("product-description").textContent=product.description;
            const images=[product.image_url,...[product.image2,product.image3].filter(Boolean).map(f=>"/uploads/"+encodeURIComponent(f))].filter(Boolean);
            const switches=document.getElementById("image-switch");
            for(const [i,src] of images.entries()){
                const b=shopEl("button","画像 "+(i+1));
                b.onclick=()=>{const img=document.getElementById("product-image");img.src=src;img.hidden=false;};
                switches.append(b);
            }
            if(!product.image_url&&images.length){const b=switches.firstChild;setTimeout(()=>b.click(),0);}
            detailExtras(product).catch(e=>console.error(e));

            // 第22回追加：商品画像の表示
            const image = document.getElementById("product-image");

            if (image) {
                if (product.image_url) {
                    image.src = product.image_url;
                    image.hidden = false;
                } else {
                    image.removeAttribute("src");
                    image.hidden = true;
                }
            }

            // 商品名・価格・在庫の表示
            document.getElementById("product-name").innerText = product.name;
            document.getElementById("product-price").innerText =
                `¥${product.price.toLocaleString()}`;
            document.getElementById("product-stock").innerText =
                `在庫: ${product.stock}個`;

            const qtyInput = document.getElementById("quantity");
            const orderBtn = document.getElementById("order-btn");
            const addCartBtn = document.getElementById("add-to-cart-btn");
            if (product.stock <= 0) {
                qtyInput.disabled = true;
                orderBtn.disabled = true;
                orderBtn.innerText = "在庫切れ";
                addCartBtn.disabled = true;
            } else {
                qtyInput.max = product.stock;
            }

            // 既存の「注文する」ボタン
            orderBtn.onclick =
                () => orderDetailProduct(product.id);

            // 第18回追加：「カートに入れる」ボタン
            addCartBtn.onclick =
                () => addToCart();
        })
        .catch(error => {
            console.error(error);
            alert("商品の読み込みに失敗しました。");
        });
});

// カートに追加する処理
async function addToCart() {
    if (!currentProduct) return;

    const qtyInput = document.getElementById("quantity");
    const quantity = Number(qtyInput.value);

    if (!Number.isSafeInteger(quantity) || quantity <= 0 || quantity > currentProduct.stock) {
        alert("正当な数量を入力してください。");
        return;
    }

    try{
        if(await shopUser()){
            await importGuestCart();
            await shopAPI("/api/cart","POST",{action:"add",items:[{product_id:currentProduct.id,quantity}]});
            alert("カートに追加しました");return;
        }
    }catch(e){alert(e.message);return;}
    // localStorageから既存カートの取得
    let cart = guestCart();

    // すでに同じ商品がカート内にあるか確認
    const existingIndex = cart.findIndex(
        item => item.id === currentProduct.id
    );

    if (existingIndex !== -1) {
        // 同じ商品が存在する場合は数量を加算
        if(cart[existingIndex].quantity+quantity>currentProduct.stock){alert("在庫数を超えています");return;}
        cart[existingIndex].quantity += quantity;
    } else {
        // 新規商品の場合は追加
        cart.push({
            id: currentProduct.id,
            name: currentProduct.name,
            price: currentProduct.price,
            quantity: quantity
        });
    }

    // localStorageに保存
    localStorage.setItem("cart", JSON.stringify(cart));

    // メッセージ表示
    const msgDiv = document.getElementById("message");
    msgDiv.innerText = "カートに追加しました";
    msgDiv.style.display = "block";

    setTimeout(() => {
        msgDiv.style.display = "none";
    }, 3000);
}

// 既存の注文処理
function orderDetailProduct(productId) {
    const qtyInput = document.getElementById("quantity");
    const quantity = Number(qtyInput.value);

    if (!Number.isSafeInteger(quantity) || quantity <= 0 || quantity > currentProduct.stock) {
        alert("正当な数量を入力してください。");
        return;
    }

    const payload = {
        product_id: productId,
        quantity: quantity, address_id: addressValue("address-select")
    };

    fetch("/api/orders", {
        method: "POST",
        headers: {
            "Content-Type": "application/json"
        },
        body: JSON.stringify(payload)
    })
    .then(async response => {
        if (!response.ok) {
            const msg = (await response.text()).trim();
            throw new Error(msg || "注文処理に失敗しました。");
        }
        return response.json();
    })
    .then(data => {
        if (!Number.isSafeInteger(data.id) || data.id <= 0) {
            throw new Error("注文IDを取得できませんでした。");
        }

        window.location.href = `payment.html?orders=${data.id}`;
    })
    .catch(error => {
        console.error(error);
        alert(error.message);
    });
}
async function detailExtras(product){
    const btn=document.getElementById("wishlist-btn");
    const me=await shopUser();
    if(!me){btn.onclick=()=>{location.href="login.html";};}
    else {
        let saved=(await shopAPI("/api/wishlist")).some(p=>p.id===product.id);
        const label=()=>btn.textContent=saved?"ほしい物リストから解除":"ほしい物リストに保存";
        label();btn.onclick=async()=>{btn.disabled=true;try{await shopAPI("/api/wishlist",saved?"DELETE":"POST",{product_id:product.id});saved=!saved;label();}catch(e){alert(e.message);}finally{btn.disabled=false;}};
    }
    await fillAddresses("address-select");
    if(product.category){
        const related=(await shopAPI("/api/products")).filter(p=>p.id!==product.id&&p.category===product.category).slice(0,4);
        for(const p of related){const li=shopEl("li");li.append(shopLink(p.id,p.name));document.getElementById("related-products").append(li);}
    }
    if(!document.getElementById("related-products").children.length)document.getElementById("related-products").append(shopEl("li","関連商品はありません。"));
    await loadReviews(product.id);
}
async function loadReviews(id){
    const data=await shopAPI("/api/reviews?id="+id);
    document.getElementById("review-summary").textContent="平均評価 "+data.average.toFixed(1)+" / 5（"+data.count+"件）";
    const list=document.getElementById("review-list");list.replaceChildren();
    for(const r of data.items){
        list.append(shopEl("li",r.username+"："+"★".repeat(r.stars)+" "+r.comment));
        if(r.mine){document.getElementById("review-stars").value=r.stars;document.getElementById("review-comment").value=r.comment;}
    }
    const form=document.getElementById("review-form");form.hidden=!data.can_review;
    document.getElementById("review-note").textContent=data.can_review?"投稿済みの場合は更新されます。":"決済済みの購入者が投稿できます。";
    form.onsubmit=async e=>{e.preventDefault();try{await shopAPI("/api/reviews","POST",{product_id:id,stars:Number(document.getElementById("review-stars").value),comment:document.getElementById("review-comment").value});await loadReviews(id);}catch(err){alert(err.message);}};
}
