// Mostra o total enquanto o comprador preenche o formulário de compra. É só
// informativo: o servidor recalcula tudo ao salvar.
(function () {
  const form = document.querySelector('form[data-preco]');
  if (!form) return;
  const preco = Number(form.dataset.preco); // centavos
  const saida = form.querySelector('[data-total]');
  const reais = (c) => 'R$ ' + (c / 100).toLocaleString('pt-BR', { minimumFractionDigits: 2, maximumFractionDigits: 2 });

  function atualizar() {
    const quantidade = parseInt(form.elements.quantidade.value, 10);
    if (!(quantidade >= 1) || !(preco > 0)) {
      saida.textContent = '';
      return;
    }
    const total = preco * quantidade;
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
