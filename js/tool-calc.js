'use strict';
defineTool({
  name: 'calculator', title: 'Калькулятор', icon: '🧮', defaultPerm: 'allow',
  description: 'Точно вычисляет арифметическое выражение: + - * / ^ ( ) и проценты ("15% от 200", "500 + 10%"). Используй для любых расчётов вместо подсчёта в уме.',
  params: {expression: {type: 'string', description: 'выражение, например 15000-(700+1500+500)-2000'}}, required: ['expression'],
  async run({expression}) {
    const value = calculate(String(expression));
    return {result: expression + ' = ' + value, note: '🧮 ' + expression + ' = ' + value, silent: true};
  },
});
