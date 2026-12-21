// Passkey ceremonies for the browser: sign-in, registration, an enrollment
// invite, and adding a passkey to an existing account.
//
// This is the one script the CSP allows to touch credential APIs, and the only
// script that posts JSON rather than HTML. The server returns the challenge and
// options; this file converts the base64url fields to and from bytes, calls
// navigator.credentials, and posts the result back. It never decides who the
// account is: the server resolves that from the assertion.
(function(){
  const csrf = (document.querySelector('meta[name="csrf"]') || {}).content || '';
  function b64(s){s=s.replace(/-/g,'+').replace(/_/g,'/');while(s.length%4)s+='=';const bin=atob(s);const out=new Uint8Array(bin.length);for(let i=0;i<bin.length;i++)out[i]=bin.charCodeAt(i);return out}
  function enc(buf){const b=new Uint8Array(buf);let s='';for(let i=0;i<b.length;i++)s+=String.fromCharCode(b[i]);return btoa(s).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'')}
  function prepCreate(o){o.publicKey.challenge=b64(o.publicKey.challenge);o.publicKey.user.id=b64(o.publicKey.user.id);(o.publicKey.excludeCredentials||[]).forEach(c=>c.id=b64(c.id));return o.publicKey}
  function prepGet(o){o.publicKey.challenge=b64(o.publicKey.challenge);(o.publicKey.allowCredentials||[]).forEach(c=>c.id=b64(c.id));return o.publicKey}
  function resp(c){const r=c.response;const out={id:c.id,rawId:enc(c.rawId),type:c.type,clientExtensionResults:c.getClientExtensionResults()};if(r.attestationObject){out.response={clientDataJSON:enc(r.clientDataJSON),attestationObject:enc(r.attestationObject)};if(r.getTransports)out.response.transports=r.getTransports()}else{out.response={clientDataJSON:enc(r.clientDataJSON),authenticatorData:enc(r.authenticatorData),signature:enc(r.signature)};if(r.userHandle)out.response.userHandle=enc(r.userHandle)}if(c.authenticatorAttachment)out.authenticatorAttachment=c.authenticatorAttachment;return out}
  async function post(url,body,withCSRF){const h={'Content-Type':'application/json'};if(withCSRF)h['X-Vole-CSRF']=csrf;const r=await fetch(url,{method:'POST',headers:h,body:JSON.stringify(body),credentials:'same-origin'});let d={};try{d=await r.json()}catch(e){}if(!r.ok)throw new Error(d.error||r.statusText);return d}
  function passkeySupport(){
    if(!window.PublicKeyCredential||!navigator.credentials)throw new Error('This browser cannot use passkeys. Try a current version of Chrome, Safari, Edge, or Firefox.');
  }
  function message(err){
    if(err&&err.name==='NotAllowedError')return 'The passkey prompt was cancelled or timed out. Try again when you are ready.';
    if(err&&err.name==='InvalidStateError')return 'A passkey for this account may already exist on this device. Try signing in instead, or use another device.';
    if(err&&err.name==='NotSupportedError')return 'This device cannot create or use this kind of passkey. Try another browser or device.';
    const text=(err&&err.message)||String(err);
    if(text==='that account name is already taken')return 'That account name is already taken. Choose another, or sign in if it is yours.';
    return text;
  }
  function clearError(form){form.querySelectorAll('[data-auth-error]').forEach(function(e){e.textContent=''})}
  function fail(form,err){
    const nodes=form.querySelectorAll('[data-auth-error]');
    let e=null;
    for(const n of nodes){if(!n.closest('[hidden]')){e=n;break}}
    if(!e)e=nodes[0];
    const text=message(err);
    if(e)e.textContent=text;else alert(text);
  }
  function setBusy(form,busy){
    form.querySelectorAll('button').forEach(function(b){b.disabled=busy});
    const btn=form.querySelector('button[type=submit]');if(!btn)return;
    if(busy){
      if(btn.dataset.idleLabel===undefined)btn.dataset.idleLabel=btn.innerHTML;
      btn.setAttribute('aria-busy','true');btn.classList.add('spinning');
      const labels={login:'Signing in…',invite:'Creating passkey…',register:'Creating passkey…',passkey:'Waiting for passkey…','device-link':'Waiting for passkey…'};
      const label=labels[form.dataset.auth]||'Working…';
      btn.innerHTML='';
      const mark=document.createElement('span');mark.className='spinner';mark.setAttribute('aria-hidden','true');
      btn.appendChild(mark);btn.appendChild(document.createTextNode(label));
    }else{
      btn.removeAttribute('aria-busy');btn.classList.remove('spinning');
      if(btn.dataset.idleLabel!==undefined){btn.innerHTML=btn.dataset.idleLabel;delete btn.dataset.idleLabel}
    }
  }
  function showStep(form,step){
    form.dataset.step=step;
    form.querySelectorAll('[data-auth-step]').forEach(function(el){el.hidden=el.dataset.authStep!==step});
    clearError(form);
    const target=form.querySelector('[data-auth-step="'+step+'"] h1')||form.querySelector('[data-auth-step="'+step+'"] button');
    if(target){target.setAttribute('tabindex','-1');target.focus()}
  }
  async function signInWithPasskey(form,username,mediation){
    passkeySupport();
    const b=await post('/-/auth/login/begin',username?{username:username}:{});
    const opts={publicKey:prepGet(b)};
    if(mediation)opts.mediation=mediation;
    const c=await navigator.credentials.get(opts);
    const done=await post('/-/auth/login/finish',resp(c));
    location.href=form.dataset.next||done.redirect||'/';
  }
  async function beginRegistration(form){
    const username=form.username.value.trim();
    const b=await post('/-/auth/register/begin',{username:username});
    form._registration=b;
    form._registrationName=username;
    const chosen=form.querySelector('[data-register-chosen]');
    if(chosen)chosen.textContent=username;
    showStep(form,'passkey');
  }
  async function finishRegistration(form){
    if(!form._registration)throw new Error('Your registration expired. Go back and try again.');
    passkeySupport();
    const c=await navigator.credentials.create({publicKey:prepCreate(form._registration)});
    const done=await post('/-/auth/register/finish',resp(c));
    location.href=done.redirect||'/-/welcome';
  }
  document.querySelectorAll('form[data-auth]').forEach(function(form){
    form.addEventListener('input',function(){clearError(form)});
    form.addEventListener('submit',async function(ev){
      ev.preventDefault();
      if(form.dataset.busy==='1')return;
      form.dataset.busy='1';clearError(form);setBusy(form,true);
      try{
        if(form.dataset.auth==='login'){
          await signInWithPasskey(form,form.username.value.trim());
        }else if(form.dataset.auth==='invite'){
          // The token is in the fragment, which the browser never sends to the
          // server in a request line or a Referer. It is read here and posted.
          const token=location.hash.replace(/^#/,'');
          if(!token)throw new Error('This enrollment link is incomplete. Ask an instance admin for a new one.');
          passkeySupport();
          const label=form.label?form.label.value.trim():'';
          const b=await post('/-/auth/invite/begin',{token:token,label:label});
          const who=(b.publicKey&&b.publicKey.user&&b.publicKey.user.name)||'';
          const accountBox=form.querySelector('[data-invite-account]');
          if(accountBox&&who){
            const accountName=accountBox.querySelector('[data-invite-account-name]');
            if(accountName)accountName.textContent=who;
            accountBox.hidden=false;
          }
          const c=await navigator.credentials.create({publicKey:prepCreate(b)});
          const done=await post('/-/auth/invite/finish',resp(c));
          location.href=done.redirect||'/';
        }else if(form.dataset.auth==='register'){
          if(form.dataset.step==='passkey'){
            await finishRegistration(form);
          }else{
            await beginRegistration(form);
          }
        }else if(form.dataset.auth==='passkey'){
          passkeySupport();
          const b=await post('/-/account/passkeys/begin',{label:form.label.value.trim()},true);
          const c=await navigator.credentials.create({publicKey:prepCreate(b)});
          await post('/-/account/passkeys/finish',resp(c),true);
          location.reload();
        }else if(form.dataset.auth==='device-link'){
          passkeySupport();
          const b=await post('/-/account/passkeys/device/begin',{},true);
          const c=await navigator.credentials.get({publicKey:prepGet(b)});
          const done=await post('/-/account/passkeys/device/finish',resp(c),true);
          const result=form.querySelector('[data-device-link-result]');
          const input=form.querySelector('[data-device-link]');
          const copy=form.querySelector('[data-copy-device-link]');
          const qr=form.querySelector('[data-device-link-qr]');
          const expires=form.querySelector('[data-device-link-expires]');
          const create=form.querySelector('[data-device-link-create]');
          const cancel=form.querySelector('[data-device-link-cancel]');
          const doneBtn=form.querySelector('[data-device-link-done]');
          if(input){input.value=done.link||'';input.title=done.link||'';}
          if(copy)copy.setAttribute('data-copy',done.link||'');
          if(qr){
            if(done.qr){qr.src=done.qr;qr.hidden=false;}
            else{qr.removeAttribute('src');qr.hidden=true;}
          }
          if(expires)expires.textContent=done.expires?new Date(done.expires).toLocaleString():'';
          if(create)create.hidden=true;
          if(cancel)cancel.hidden=true;
          if(doneBtn)doneBtn.hidden=false;
          if(result)result.hidden=false;
          requestAnimationFrame(function(){if(copy)copy.focus();else if(input)input.focus();});
        }
      }catch(err){fail(form,err)}finally{form.dataset.busy='';setBusy(form,false)}
    })
  })

  const registerForm=document.querySelector('form[data-auth="register"]');
  if(registerForm){
    const preview=registerForm.querySelector('[data-register-preview]');
    const nameSpan=registerForm.querySelector('[data-register-name]');
    const nameInput=registerForm.querySelector('input[name="username"]');
    if(preview&&nameSpan&&nameInput){
      const update=function(){
        const name=nameInput.value.trim();
        nameSpan.textContent=name||'your-name';
        preview.hidden=!name;
      };
      nameInput.addEventListener('input',update);
      update();
    }
    const back=registerForm.querySelector('[data-auth-back]');
    if(back)back.addEventListener('click',function(){
      registerForm._registration=null;
      showStep(registerForm,'name');
      if(nameInput)nameInput.focus();
    });
  }

  // Conditional UI puts a saved passkey in the account field's autofill menu.
  // The request starts only where the browser advertises support; the form below
  // remains the fallback for browsers without it and for a non-discoverable
  // passkey. A cancelled or empty autofill is not an error to show on page load.
  const loginForm=document.querySelector('form[data-auth="login"]');
  if(loginForm&&window.PublicKeyCredential&&typeof PublicKeyCredential.isConditionalMediationAvailable==='function'){
    PublicKeyCredential.isConditionalMediationAvailable().then(function(ok){
      if(!ok)return;
      signInWithPasskey(loginForm,'','conditional').catch(function(){});
    }).catch(function(){});
  }
})();
