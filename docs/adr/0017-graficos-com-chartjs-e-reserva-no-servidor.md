# Gráficos com Chart.js e reserva no servidor

Os gráficos eram só uma barra em SVG feita no servidor, sem script. Por decisão do usuário, os painéis passam a usar o Chart.js, que dá gráficos maiores, comparação entre eventos e detalhes ao passar o mouse. O servidor continua calculando tudo e manda os dados no atributo `data-grafico`; `graficos.js` só desenha. Os números aparecem sempre em HTML, e a barra em SVG continua no resumo do evento para quem está sem script.

## Considered Options

- Só o SVG do servidor: sem dependência, mas cada gráfico novo exigiria escrever eixos, legendas e detalhes à mão.
- Chart.js por CDN: a CSP só permite arquivos do próprio site, e o painel dependeria de outro servidor.

## Consequences

O Chart.js (4.5.1, MIT) fica embutido no binário e é atualizado à mão: o `govulncheck` não olha JavaScript. Só as páginas com gráfico o carregam. O canvas não é lido por leitores de tela, então um gráfico novo precisa vir com os números em texto.
