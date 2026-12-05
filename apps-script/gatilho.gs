// Avisa o sistema de cobrança quando a planilha muda. Só o ID da planilha é
// enviado; o servidor relê os dados pela Sheets API.
//
// 1. Na planilha: Extensões > Apps Script, cole este arquivo.
// 2. Configurações do projeto > Propriedades do script:
//      SYNC_URL   = https://SEU-DOMINIO/api/sincronizar
//      SYNC_TOKEN = o mesmo valor do servidor
//    Quem pode editar a planilha consegue ver essas propriedades.
// 3. Rode a função instalar() uma vez e autorize.

function instalar() {
  const planilha = SpreadsheetApp.getActive();
  ScriptApp.getProjectTriggers().forEach((t) => ScriptApp.deleteTrigger(t));
  ScriptApp.newTrigger('aoEditar').forSpreadsheet(planilha).onEdit().create();
  ScriptApp.newTrigger('aoMudar').forSpreadsheet(planilha).onChange().create();
}

function aoEditar() {
  avisar();
}

// Edições de célula já chegam por aoEditar; aqui importam linhas apagadas etc.
function aoMudar(e) {
  if (e.changeType !== 'EDIT') avisar();
}

function avisar() {
  const props = PropertiesService.getScriptProperties();
  const resposta = UrlFetchApp.fetch(props.getProperty('SYNC_URL'), {
    method: 'post',
    contentType: 'application/json',
    headers: { Authorization: 'Bearer ' + props.getProperty('SYNC_TOKEN') },
    payload: JSON.stringify({ planilha_id: SpreadsheetApp.getActive().getId() }),
    muteHttpExceptions: true,
  });
  if (resposta.getResponseCode() !== 200) {
    console.warn('Sincronização: ' + resposta.getResponseCode() + ' ' + resposta.getContentText());
  }
}
