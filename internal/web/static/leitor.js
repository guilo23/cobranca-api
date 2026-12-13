// Leitor de QR da portaria. Lê pela câmera com jsQR (1.4.0, do npm, em
// /static/jsqr: o leitor nativo não existe no iPhone), manda o conteúdo ao
// servidor e mostra a resposta dele; nada é decidido aqui. Os formulários da
// página também passam por aqui, para a câmera não fechar a cada leitura.
(function () {
  const leitor = document.getElementById('leitor');
  const resultado = document.getElementById('resultado');
  if (!leitor || !resultado) return;
  const video = document.getElementById('camera');
  const estado = document.getElementById('estado-da-camera');
  const abrir = document.getElementById('abrir-camera');
  const tela = document.createElement('canvas');
  const pincel = tela.getContext('2d', { willReadFrequently: true });
  const LADO = 640; // maior lado da imagem analisada
  const ESPERA = 15000; // ms até desistir do servidor

  let ocupado = false; // pedido em andamento
  let lendo = resultado.childElementCount === 0; // falso com uma resposta na tela
  let abrindo = false;
  // O QR recém-respondido costuma continuar na frente da câmera.
  let ultimo = '';
  let ignorarAte = 0;

  leitor.hidden = false;

  function mostrar(texto) { estado.textContent = texto; }

  function retomar() {
    resultado.replaceChildren();
    ignorarAte = Date.now() + 3000;
    lendo = true;
    if (video.srcObject) mostrar('Aponte para o QR do ingresso.');
  }

  function erroNaTela(texto) {
    const p = document.createElement('p');
    p.className = 'cartao resposta amarelo';
    p.textContent = texto;
    resultado.replaceChildren(p);
    resultado.scrollIntoView({ block: 'start' });
  }

  async function enviar(endereco, dados) {
    if (ocupado) return;
    ocupado = true;
    lendo = false;
    mostrar('Consultando…');
    const desistir = new AbortController();
    const prazo = setTimeout(function () { desistir.abort(); }, ESPERA);
    try {
      const resp = await fetch(endereco, { method: 'POST', body: new URLSearchParams(dados), signal: desistir.signal });
      if (resp.redirected) { // sessão encerrada
        location.assign('/login');
        return;
      }
      const pagina = new DOMParser().parseFromString(await resp.text(), 'text/html');
      const novo = pagina.getElementById('resultado');
      if (!novo) throw new Error('resposta ' + resp.status);
      resultado.replaceChildren(...novo.childNodes);
      resultado.scrollIntoView({ block: 'start' });
      if (navigator.vibrate) navigator.vibrate(resultado.querySelector('.verde, .registrada') ? 80 : [80, 80, 80]);
      mostrar('Toque em "Ler o próximo" para continuar.');
    } catch (e) {
      // O pedido pode ter chegado: só uma nova leitura diz se a entrada valeu.
      erroNaTela('Sem resposta do servidor. Confira a internet e leia o QR de novo antes de liberar.' +
        (endereco.endsWith('/entrada') ? ' Se aparecer "já usado" com a hora de agora, a sua confirmação valeu.' : ''));
      lendo = true;
      mostrar('Aponte para o QR do ingresso.');
    } finally {
      clearTimeout(prazo);
      ocupado = false;
    }
  }

  document.addEventListener('submit', function (e) {
    const form = e.target.closest('main form');
    if (!form) return;
    e.preventDefault();
    const dados = new FormData(form);
    if (form.elements.cpf) {
      form.elements.cpf.blur(); // fecha o teclado do celular
      form.reset();
    }
    enviar(form.action, dados);
  });

  resultado.addEventListener('click', function (e) {
    if (!e.target.closest('[data-proximo]')) return;
    e.preventDefault();
    retomar();
  });

  function analisar() {
    if (lendo && !ocupado && video.readyState >= 2 && video.videoWidth) {
      const escala = Math.min(1, LADO / Math.max(video.videoWidth, video.videoHeight));
      tela.width = Math.round(video.videoWidth * escala);
      tela.height = Math.round(video.videoHeight * escala);
      pincel.drawImage(video, 0, 0, tela.width, tela.height);
      const imagem = pincel.getImageData(0, 0, tela.width, tela.height);
      const qr = jsQR(imagem.data, imagem.width, imagem.height, { inversionAttempts: 'dontInvert' });
      if (qr && qr.data && !(qr.data === ultimo && Date.now() < ignorarAte)) {
        ultimo = qr.data;
        enviar(leitor.dataset.consultar, { token: qr.data });
      }
    }
    setTimeout(analisar, 120);
  }

  async function abrirCamera() {
    if (abrindo) return;
    if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
      mostrar('Este navegador não abre a câmera. Use o endereço com https ou busque pelo CPF.');
      return;
    }
    abrindo = true;
    abrir.hidden = true;
    mostrar('Abrindo a câmera…');
    try {
      const imagem = await navigator.mediaDevices.getUserMedia({
        audio: false,
        video: { facingMode: 'environment', width: { ideal: 1280 }, height: { ideal: 720 } },
      });
      imagem.getVideoTracks()[0].addEventListener('ended', cameraParou);
      video.srcObject = imagem;
      await video.play();
      mostrar(lendo ? 'Aponte para o QR do ingresso.' : 'Toque em "Ler o próximo" para continuar.');
    } catch (e) {
      cameraParou();
      mostrar(e.name === 'NotAllowedError'
        ? 'A câmera não foi permitida. Libere nas configurações do navegador ou busque pelo CPF.'
        : 'Não foi possível abrir a câmera. Tente de novo ou busque pelo CPF.');
    } finally {
      abrindo = false;
    }
  }

  // O celular encerra a câmera ao bloquear a tela ou trocar de aplicativo.
  function cameraParou() {
    if (video.srcObject) video.srcObject.getTracks().forEach(function (t) { t.stop(); });
    video.srcObject = null;
    abrir.hidden = false;
    mostrar('A câmera parou.');
  }

  document.addEventListener('visibilitychange', function () {
    if (document.hidden || abrindo) return;
    const imagem = video.srcObject;
    if (!imagem || imagem.getVideoTracks()[0].readyState === 'ended') abrirCamera();
    else video.play().catch(function () {});
  });

  abrir.addEventListener('click', abrirCamera);
  abrirCamera();
  analisar();
})();
