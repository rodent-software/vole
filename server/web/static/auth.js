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
  function fail(form,err){const e=form.querySelector('[data-auth-error]')||document.querySelector('[data-auth-error]');if(e)e.textContent=err.message||String(err);else alert(err.message||String(err))}
  async function signInWithPasskey(form,username,mediation){
    const b=await post('/-/auth/login/begin',username?{username:username}:{});
    const opts={publicKey:prepGet(b)};
    if(mediation)opts.mediation=mediation;
    const c=await navigator.credentials.get(opts);
    await post('/-/auth/login/finish',resp(c));
    location.href=form.dataset.next||'/';
  }
  document.querySelectorAll('form[data-auth]').forEach(function(form){
    form.addEventListener('submit',async function(ev){
      ev.preventDefault();const btn=form.querySelector('button[type=submit]');if(btn)btn.disabled=true;
      try{
        if(form.dataset.auth==='login'){
          await signInWithPasskey(form,form.username.value.trim());
        }else if(form.dataset.auth==='invite'){
          // The token is in the fragment, which the browser never sends to the
          // server in a request line or a Referer. It is read here and posted.
          const token=location.hash.replace(/^#/,'');
          if(!token)throw new Error('This enrollment link is incomplete. Ask an instance admin for a new one.');
          const b=await post('/-/auth/invite/begin',{token:token});
          const c=await navigator.credentials.create({publicKey:prepCreate(b)});
          await post('/-/auth/invite/finish',resp(c));
          location.href='/';
        }else if(form.dataset.auth==='register'){
          const b=await post('/-/auth/register/begin',{username:form.username.value.trim()});
          const c=await navigator.credentials.create({publicKey:prepCreate(b)});
          await post('/-/auth/register/finish',resp(c));
          location.href='/';
        }else if(form.dataset.auth==='passkey'){
          const b=await post('/-/account/passkeys/begin',{label:form.label.value.trim()},true);
          const c=await navigator.credentials.create({publicKey:prepCreate(b)});
          await post('/-/account/passkeys/finish',resp(c),true);
          location.reload();
        }
      }catch(err){fail(form,err);if(btn)btn.disabled=false}
    })
  })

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