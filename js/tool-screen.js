'use strict';
defineTool({
  name: 'screenshot', title: 'Скриншот экрана', icon: '📷', defaultPerm: 'ask',
  description: 'Делает снимок экрана ПК (окно Железяки прячется) и показывает его тебе как изображение. Только если пользователь просит посмотреть на экран.',
  async run() {
    const blob = await (await request('screenshot', {method: 'POST'})).blob();
    const parts = await readFile(new File([blob], 'screen.png', {type: 'image/png'}));
    return {result: 'Скриншот сделан.', images: parts.filter(p => p.image).map(p => p.image.split(',')[1]), note: '📷 Сделала скриншот'};
  },
});
