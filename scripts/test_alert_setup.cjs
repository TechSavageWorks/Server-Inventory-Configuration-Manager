// Real embedded application page with the workspace's in-memory Alerts API.
// Never opens an external sign-in page or delivers mail.
const assert = require('assert');
module.exports = async function({fixture, browser, goTool}) {
  const f = await fixture(browser);
  const p = f.page, api = f.alerts;
  const dlg = p.locator('#alMailSetup');
  const get = name => dlg.locator('#alMail' + name);
  const calls = name => api.calls.filter(x => x.path === '/api/alerts/' + name);
  const open = async address => {
    await p.locator('[data-al-add="smtp"]').click();
    await get('Address').fill(address);
  };
  async function checkStep(label) {
    const bad = await dlg.evaluate(d => {
      const box = d.getBoundingClientRect(), actions = d.querySelector('.al-footer').getBoundingClientRect();
      return box.x < -1 || box.right > innerWidth + 1 || box.y < -1 || box.bottom > innerHeight + 1 ||
        actions.bottom > innerHeight + 1 || d.scrollWidth > d.clientWidth + 1 ||
        Array.from(d.querySelectorAll('.about-body,.al-form,.al-footer')).some(x => x.scrollWidth > x.clientWidth + 1);
    });
    assert(!bad, 'Setup clipped at ' + label);
    if (process.env.SIMM_MAIL_SHOTS) {
      await dlg.screenshot({path: process.env.SIMM_MAIL_SHOTS + '/' + label + '.png'});
    }
  }
  try {
    p.setDefaultTimeout(15000);
    await goTool(f,'alerts');
    await p.setViewportSize({width:1008,height:690});
    await open('sender@gmail.com');
    assert.equal(await get('Service').inputValue(), 'google');
    await checkStep('suggestion');
    for (const [domain, method] of [['GMAIL.COM','google'],['hotmail.com','personal'],['icloud.com','smtp-icloud'],
      ['yahoo.com','smtp-yahoo'],['fastmail.com','smtp-fastmail'],['gmail.com.example.com','']]) {
      await get('Address').fill('sender@'+domain);
      assert.equal(await get('Service').inputValue(),method);
    }
    await get('Next').click();
    assert.match(await get('Status').textContent(),/Choose a mail service/);
    await get('Service').selectOption('smtp-gmail');
    await get('Address').fill('sender@example.com');
    assert.equal(await get('Service').inputValue(),'smtp-gmail','explicit selection wins');
    await get('Next').click();
    assert.match(await get('Fields').textContent(),/smtp.gmail.com.*587.*STARTTLS/);
    await get('Password').fill('demo value');
    await get('Back').click();
    await get('Service').selectOption('smtp-yahoo');
    await get('Next').click();
    assert.equal(await get('Password').inputValue(),'');
    assert.match(await get('Fields').textContent(),/smtp.mail.yahoo.com.*465.*TLS/);
    await p.keyboard.press('Escape');
    assert.equal(calls('save').length,0,'cancel did not persist a channel');
    for(const [method, match] of [
      ['smtp-icloud',/smtp.mail.me.com.*587.*STARTTLS/],
      ['smtp-fastmail',/smtp.fastmail.com.*465.*TLS/],
      ['smtp-smtp2go',/mail.smtp2go.com.*465.*TLS/],
      ['smtp-brevo',/smtp-relay.brevo.com.*465.*TLS/],
      ['smtp-m365',/smtp.office365.com.*SMTP.Send/],
      ['smtp-outlook',/smtp-mail.outlook.com.*SMTP.Send/],
      ['m365',/admin approval/],['google',/app password/],['connector',/MX endpoint/]
    ]){
      await open('team@example.com');
      await get('Service').selectOption(method);
      await get('Next').click();
      assert.match(await get('Fields').textContent(),match);
      if(['m365','google','connector','smtp-m365','smtp-outlook'].includes(method)){
        assert.equal(await get('Password').count(),0);
      }
      await get('Close').click();
    }
    assert.equal(calls('save').length,0);
    await open('sender@example.com');
    await get('Service').selectOption('other');
    await get('Next').click();
    await get('Host').fill('old.example.com');
    await get('Password').fill('old-demo');
    await get('Host').fill('smtp.example.com');
    assert.equal(await get('Password').inputValue(),'','password stayed with the old server');
    await get('Port').fill('465');
    await get('User').fill('email-login');
    await get('Password').fill('fictional-smtp-pass');
    await get('To').fill('operations@example.com, test@example.com');
    assert.equal(await get('Security').inputValue(),'tls');
    await checkStep('smtp');
    await get('Save').click();
    await get('Test').waitFor();
    assert.match(await get('Fields').textContent(),/smtp.example.com.*465.*TLS/);
    assert.equal(await get('Enable').isVisible(),false);
    assert.equal(calls('test').length,0);
    const added=calls('save')[0].body.channels[0];
    assert.equal(added.enabled,false);
    assert.equal(added.user,'email-login');
    assert.equal(added.port,465);
    assert.equal(added.secrets.password,'fictional-smtp-pass');
    assert(!((await p.content()).includes('fictional-smtp-pass')));
    assert.equal(api.settings.rules.length,0);
    await get('TestTo').selectOption('test@example.com');
    api.testFail[added.name]='Relay refused the test.';
    await get('Test').click();
    await p.waitForFunction(()=>/refused/.test(document.getElementById('alMailStatus').textContent));
    assert.equal(await get('Enable').isVisible(),false);
    delete api.testFail[added.name];
    await get('Test').click();
    await get('Enable').waitFor();
    assert.deepEqual(calls('test').map(x=>x.body.recipient),['test@example.com','test@example.com']);
    assert.equal(api.settings.channels[0].to.length,2);
    await checkStep('test');
    await get('Enable').click();
    await dlg.waitFor({state:'hidden'});
    assert.deepEqual(api.settings.rules[0].channels,[added.id]);
    assert(api.settings.enabled && api.settings.channels[0].enabled);
    const firstRule=api.settings.rules[0];
    await p.setViewportSize({width:784,height:522});
    await open('notify@example.com');
    await get('Service').selectOption('relay');
    await get('Next').click();
    assert.equal(await get('Password').count(),0);
    await get('Host').fill('relay.example.com');
    await get('To').fill('operations@example.com');
    await checkStep('relay');
    await get('Save').click();
    await get('Test').waitFor();
    assert.equal(api.settings.channels[1].auth,'none');
    assert.equal(api.settings.channels[1].port,25);
    assert.deepEqual(api.settings.rules[0],firstRule,'no automatic delivery to another customer');
    await get('Close').click();
    assert(!api.settings.channels[1].enabled);
    await open('mailbox@outlook.com');
    await get('Next').click();
    assert.equal(await get('Password').count(),0);
    await get('To').fill('test@example.com');
    await get('Save').click();
    await get('SignIn').waitFor();
    assert.match(await get('Fields').textContent(),/account you choose in the browser/);
    const ms=api.settings.channels[2];
    assert(ms.cloudMail && ms.tenant==='consumers' && ms.auth==='microsoft');
    assert.equal(await get('Test').isVisible(),false);
    await get('SignIn').click();
    await get('Copy').waitFor();
    await get('SignIn').click();
    await p.waitForFunction(()=>/stopped/.test(document.querySelector('#alMailFields').textContent));
    await get('SignIn').click();
    await get('Copy').waitFor();
    api.secrets[ms.id].refreshToken='mock';
    api.oauth.state='done';
    await get('Test').waitFor();
    await get('Test').click();
    await get('Enable').waitFor();
    await get('Enable').click();
    assert.match(await get('Status').textContent(),/Select an active rule/);
    await get('Fields').locator('input[type=checkbox]').first().check();
    await get('Enable').click();
    await dlg.waitFor({state:'hidden'});
    assert.deepEqual(api.settings.rules[0].channels,[added.id,ms.id]);
    assert.equal(api.secrets[added.id].password,'fictional-smtp-pass');
    const card=p.locator('#alPane [data-al-ch]');
    await card.locator('select').first().selectOption('gmail');
    assert.equal(await card.locator('[data-al-oauth]').textContent(),'Sign in with Google');
    assert.equal(await card.locator('[data-al-oauth-status]').textContent(),'Not signed in.');
    await card.locator('select').first().selectOption('other');
    await card.locator('select').nth(1).selectOption('m365');
    assert.equal(await card.locator('select').nth(3).inputValue(),'microsoft');
    assert.equal(await card.locator('[data-al-oauth]').textContent(),'Sign in with Microsoft');
  } finally {
    await f.close();
  }
  // Local development builds can lack either or both provider registrations.
  const local=await fixture(browser);
  try {
    local.alerts.mailProviders={m365:false,gmail:false};
    await goTool(local,'alerts');
    const page=local.page;
    await page.locator('[data-al-add="smtp"]').click();
    await page.locator('#alMailAddress').fill('test@outlook.com');
    const service=page.locator('#alMailService');
    assert.equal(await service.inputValue(),'smtp-outlook');
    assert.equal(await service.locator('option[value=google],option[value=m365],option[value=personal]').count(),0);
    assert.match(await page.locator('#alMailFields').textContent(),/unavailable in this build/);
    await page.locator('#alMailAddress').fill('test@gmail.com');
    assert.equal(await service.inputValue(),'smtp-gmail');
    await page.locator('#alMailNext').click();
    await page.locator('#alMailPassword').fill('demo pass word');
    await page.locator('#alMailTo').fill('test@example.com');
    await page.locator('#alMailSave').click();
    await page.locator('#alMailTest').waitFor();
    const ch=local.alerts.settings.channels[0];
    assert.equal(ch.host,'smtp.gmail.com');
    assert.equal(ch.security,'starttls');
    assert.equal(ch.user,'test@gmail.com');
    assert.equal(local.alerts.secrets[ch.id].password,'demopassword');
    assert.equal(local.alerts.calls.filter(c=>c.path==='/api/alerts/test').length,0);
    assert(!ch.enabled);
  } finally {
    await local.close();
  }
};
