// Botões "Copiar" das páginas do comprador: data-copiar aponta para o id do
// campo. Sem JavaScript, o botão fica escondido e o código pode ser copiado à
// mão; por isso ele só aparece aqui.
(function () {
  const aviso = document.querySelector('[data-copiado]');
  const avisar = function (texto) { if (aviso) aviso.textContent = texto; };
  document.querySelectorAll('[data-copiar]').forEach(function (botao) {
    botao.hidden = false;
    botao.addEventListener('click', function () {
      const campo = document.getElementById(botao.dataset.copiar);
      if (!campo) return;
      const selecionar = function () {
        campo.focus();
        campo.select();
        avisar('O código está selecionado: copie pelo menu do celular.');
      };
      if (!navigator.clipboard || !window.isSecureContext) {
        selecionar();
        return;
      }
      navigator.clipboard.writeText(campo.value).then(function () {
        avisar('Código copiado. Agora cole no app do banco.');
      }, selecionar);
    });
  });
})();
