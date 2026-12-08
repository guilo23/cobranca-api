// Mostra o total enquanto o comprador preenche o formulário de compra. É só
// informativo: o servidor recalcula tudo ao salvar (venda.Precos).
(function () {
  const form = document.querySelector('form[data-pacote]');
  if (!form) return;
  const pacote = Number(form.dataset.pacote); // centavos; 0 no link de extras
  const extra = Number(form.dataset.extra); // centavos
  const caixa = form.elements.quer_extras; // ausente no link de extras
  const saida = form.querySelector('[data-total]');
  const reais = (c) => 'R$ ' + (c / 100).toLocaleString('pt-BR', { minimumFractionDigits: 2, maximumFractionDigits: 2 });

  function atualizar() {
    let extras = 0;
    if (!caixa || caixa.checked) {
      extras = parseInt(form.elements.extras.value, 10);
      if (!(extras >= 1)) extras = caixa ? 0 : NaN;
    }
    const total = pacote + extra * extras;
    if (!(total > 0)) {
      saida.textContent = '';
      return;
    }
    let texto = 'Total: ' + reais(total);
    const forma = form.querySelector('input[name=forma]:checked');
    const n = parseInt(form.elements.parcelas.value, 10);
    if (forma && forma.value === 'pix_parcelado' && n >= 2) {
      // Como no servidor: os centavos que sobram vão para a 1ª parcela.
      const base = Math.floor(total / n);
      const primeira = total - base * (n - 1);
      texto += primeira === base
        ? ' em ' + n + 'x de ' + reais(base)
        : ' em ' + n + 'x: 1ª de ' + reais(primeira) + ' e ' + (n - 1) + 'x de ' + reais(base);
    }
    saida.textContent = texto;
  }

  form.addEventListener('input', atualizar);
  form.addEventListener('change', atualizar);
  atualizar();
})();
