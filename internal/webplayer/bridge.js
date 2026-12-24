// SPDX-License-Identifier: GPL-3.0-or-later
// Finding the web player's service registry through React, and playing an
// ordered list as one context page, follow the player bridge of Myspoti
// (https://github.com/kota-zo/myspoti, GPL-3.0) as carried by Valen
// (https://github.com/dodo986/valen, GPL-3.0).
//
// The bridge only calls the page's own player. It patches nothing, blocks
// nothing and never reads a token, a key or audio.
(() => {
  if (window.top !== window || window.ryotunes || location.hostname !== 'open.spotify.com') return;
  const emit = message => window.ryotunesEmit(JSON.stringify(message));

  const findPlatform = () => {
    const root = document.getElementById('main') || document.body;
    if (!root) return null;
    for (const element of [root, ...root.querySelectorAll('*')]) {
      const key = Object.keys(element).find(k => k.startsWith('__reactContainer$'));
      if (!key) continue;
      const stack = [element[key]];
      while (stack.length) {
        const fiber = stack.pop();
        const value = fiber.memoizedProps && fiber.memoizedProps.value;
        if (value && typeof value === 'object' && typeof value.getRegistry === 'function') return value;
        if (fiber.sibling) stack.push(fiber.sibling);
        if (fiber.child) stack.push(fiber.child);
      }
    }
    return null;
  };

  let player, playback, connect, devices, asked = '', before = '';
  // marks the song we asked for: Spotify goes on with songs of its own choosing
  const ours = 'ryotunes';
  const isAd = item => item.type === 'ad' || /^spotify:ad:/.test(item.uri || '');
  const push = () => {
    const active = devices.getDevices().find(d => d.isActive);
    const s = player.getState();
    const item = s && s.item;
    if (!item) return;
    const paused = !!s.isPaused;
    const elapsed = paused || s.isBuffering ? 0 : (Date.now() - s.timestamp) * (s.speed || 1);
    emit({
      type: 'state', uri: item.uri, asked, before, ad: isAd(item),
      mine: item.uid === ours || item.provider === 'queue', away: !!active && !active.isLocal, paused, buffering: !!s.isBuffering,
      position: Math.max(0, s.positionAsOfTimestamp + elapsed) / 1000,
      duration: (s.duration || (item.duration && item.duration.milliseconds) || 0) / 1000,
    });
  };

  const sleep = ms => new Promise(done => setTimeout(done, ms));
  const here = () => devices.getDevices().find(d => d.isLocal);
  const within = (ms, work) => Promise.race([work, sleep(ms).then(() => { throw new Error('Spotify did not answer'); })]);

  // Spotify plays on the account's active device: the phone in another room,
  // or the ghost of a player that crashed a moment ago. This page is listed
  // about half a second after it loads, and only then can it take over.
  const playHere = async () => {
    for (let i = 0; i < 50 && !here(); i++) await sleep(100);
    for (let i = 0; here() && !here().isActive; i++) {
      try {
        await within(3000, connect.transferPlayback(here().id));
      } catch (error) {
        if (i === 2) throw error;
      }
      for (let j = 0; j < 10 && here() && !here().isActive; j++) await sleep(50);
      if (i === 2) break;
    }
    if (!here()) throw new Error('Spotify did not list this player');
    setVolume();
  };

  // Volume is sent to the active device too, so it waits until that is this
  // page: it must never change the volume of someone's phone or speaker.
  // Its promise only settles while something plays, so nobody waits for it.
  let level = 1;
  const setVolume = () => {
    if (here() && here().isActive) Promise.resolve(playback.setVolume(level)).catch(() => {});
  };

  window.ryotunes = {
    push,
    play: async (uri, position) => {
      asked = '';
      await playHere();
      const last = player.getState();
      before = (last && last.item && last.item.uri) || '';
      asked = uri;
      const context = { uri, url: 'context://' + uri + '?t=' + Date.now(), pages: [{ items: [{ uri, uid: ours }] }] };
      await player.play(context, {}, position > 0 ? { seekTo: Math.round(position * 1000) } : {});
      push();
    },
    pause: () => player.pause(),
    resume: async () => { await playHere(); await player.resume(); },
    seek: position => player.seekTo(Math.round(position * 1000)),
    next: async uri => { await player.clearQueue(); if (uri) await player.addToQueue([{ uri }]); },
    volume: value => { level = value; setVolume(); },
  };

  const boot = async (tries = 0) => {
    try {
      const platform = findPlatform();
      if (!platform) return setTimeout(boot, 100, tries);
      const registry = platform.getRegistry(), keys = {};
      for (const key of registry._map.keys()) if (key && key.description) keys[key.description] = key;
      const get = name => registry.resolve(keys[name]);
      player = get('PlayerAPI'); playback = get('PlaybackAPI');
      connect = get('ConnectAPI'); devices = get('ConnectDevicesAPI');
      const user = await get('UserAPI').getUser().catch(() => null);
      player.getEvents().addListener('update', push);
      emit({ type: 'ready', user: (user && (user.username || user.uri)) || '' });
    } catch (error) {
      // the services register one by one while the page starts
      if (tries < 50) return setTimeout(boot, 100, tries + 1);
      emit({ type: 'broken', error: String(error && error.message || error).slice(0, 200) });
    }
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', () => boot()); else boot();
})();
