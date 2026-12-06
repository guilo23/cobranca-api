// Botões "Copiar" do painel: data-copiar aponta para o id do campo.
document.addEventListener('click', function (e) {
  const botao = e.target.closest('[data-copiar]');
  if (!botao) return;
  const campo = document.getElementById(botao.dataset.copiar);
  if (!campo) return;
  campo.select();
  if (navigator.clipboard) {
    navigator.clipboard.writeText(campo.value).then(function () { botao.textContent = 'Copiado'; });
  }
});
