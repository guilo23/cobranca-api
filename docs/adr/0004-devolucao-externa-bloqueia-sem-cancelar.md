# Devolução avisada pelo PagBank bloqueia a entrada, sem cancelar a venda

Chargeback ou estorno avisado pelo PagBank, e não registrado antes pelo admin, bloqueia na portaria os ingressos da venda e gera alerta; o status da venda não muda e o admin decide entre cancelar e liberar. Não cancelamos automaticamente porque a contestação pode ser decidida a favor do negócio e a vaga já teria sido revendida. Um estorno parcial, como uma cortesia, também bloqueia até o admin liberar. O aviso de chargeback precisa ser habilitado no PagBank (preferência `CHARGEBACK`).
