// Gráficos do painel com o Chart.js. O servidor manda os dados em data-grafico
// e, sem este script, a página mostra a barra em SVG e os números.
(function () {
  'use strict';
  if (!window.Chart) return;
  const estilo = getComputedStyle(document.documentElement);
  const cor = function (nome) { return estilo.getPropertyValue('--' + nome).trim(); };
  const inteiro = new Intl.NumberFormat('pt-BR');
  const reais = new Intl.NumberFormat('pt-BR', { style: 'currency', currency: 'BRL' });
  const reaisCurto = new Intl.NumberFormat('pt-BR', { style: 'currency', currency: 'BRL', notation: 'compact', maximumFractionDigits: 1 });

  Chart.defaults.font.family = cor('fonte');
  Chart.defaults.font.size = 13;
  Chart.defaults.color = cor('fraco');
  Chart.defaults.plugins.legend.display = false; // a legenda é HTML, com os números
  if (matchMedia('(prefers-reduced-motion: reduce)').matches) Chart.defaults.animation = false;
  Object.assign(Chart.defaults.plugins.tooltip, {
    backgroundColor: cor('elevado'), titleColor: cor('texto'), bodyColor: cor('texto'),
    borderColor: cor('borda-campo'), borderWidth: 1, padding: 10, cornerRadius: 8, boxPadding: 6,
  });

  // Dinheiro vem em centavos.
  function texto(g, v) { return g.dinheiro ? reais.format(v / 100) : inteiro.format(v); }

  function rosca(g) {
    return {
      type: 'doughnut',
      data: {
        labels: g.series.map(function (s) { return s.nome; }),
        datasets: [{
          data: g.series.map(function (s) { return s.valores[0]; }),
          backgroundColor: g.series.map(function (s) { return cor(s.cor); }),
          borderColor: cor('cartao'), borderWidth: 2, hoverBorderColor: cor('cartao'),
        }],
      },
      options: {
        cutout: '74%', maintainAspectRatio: false,
        plugins: { tooltip: { callbacks: { label: function (c) { return ' ' + texto(g, c.raw); } } } },
      },
    };
  }

  // Uma barra deitada por evento, empilhada pelas séries.
  function barras(g) {
    return {
      type: 'bar',
      data: {
        labels: g.rotulos.map(function (r) { return r.length > 22 ? r.slice(0, 21) + '…' : r; }),
        datasets: g.series.map(function (s) {
          return {
            label: s.nome, data: s.valores, backgroundColor: cor(s.cor), maxBarThickness: 22, borderRadius: 4,
            borderColor: cor('cartao'), borderWidth: { right: 2 }, borderSkipped: false,
          };
        }),
      },
      options: {
        indexAxis: 'y', maintainAspectRatio: false,
        interaction: { mode: 'index', axis: 'y', intersect: false },
        scales: {
          x: {
            stacked: true, border: { display: false }, grid: { color: cor('linha') },
            ticks: { precision: 0, maxTicksLimit: 5, callback: function (v) { return g.dinheiro ? reaisCurto.format(v / 100) : inteiro.format(v); } },
          },
          y: { stacked: true, border: { display: false }, grid: { display: false }, ticks: { color: cor('texto') } },
        },
        plugins: {
          tooltip: {
            filter: function (c) { return c.raw > 0; },
            callbacks: {
              title: function (c) { return c.length ? g.rotulos[c[0].dataIndex] : ''; },
              label: function (c) { return ' ' + c.dataset.label + ': ' + texto(g, c.raw); },
            },
          },
        },
      },
    };
  }

  // Uma coluna por dia: o recebido no período escolhido.
  function dias(g) {
    const s = g.series[0];
    return {
      type: 'bar',
      data: {
        labels: g.rotulos,
        datasets: [{ label: s.nome, data: s.valores, backgroundColor: cor(s.cor), borderRadius: 3, maxBarThickness: 28 }],
      },
      options: {
        maintainAspectRatio: false,
        interaction: { mode: 'index', intersect: false },
        scales: {
          x: { border: { display: false }, grid: { display: false }, ticks: { autoSkip: true, maxRotation: 0, maxTicksLimit: 8 } },
          y: {
            beginAtZero: true, border: { display: false }, grid: { color: cor('linha') },
            ticks: { maxTicksLimit: 5, callback: function (v) { return reaisCurto.format(v / 100); } },
          },
        },
        plugins: { tooltip: { callbacks: { label: function (c) { return ' ' + texto(g, c.raw); } } } },
      },
    };
  }

  document.querySelectorAll('[data-grafico]').forEach(function (figura) {
    const g = JSON.parse(figura.dataset.grafico);
    const tela = figura.querySelector('.tela-do-grafico');
    const canvas = document.createElement('canvas');
    canvas.setAttribute('role', 'img');
    canvas.setAttribute('aria-label', g.titulo);
    const reserva = tela.querySelector('.barra');
    if (reserva) reserva.remove();
    tela.style.height = g.tipo === 'rosca' ? '180px' : g.tipo === 'dias' ? '220px' : 44 + 46 * g.rotulos.length + 'px';
    tela.prepend(canvas);
    const centro = tela.querySelector('.centro');
    if (centro) centro.hidden = false;
    const bloco = figura.closest('[hidden]'); // os que só existem com script
    if (bloco) bloco.hidden = false;
    new Chart(canvas, g.tipo === 'rosca' ? rosca(g) : g.tipo === 'dias' ? dias(g) : barras(g));
  });
})();
