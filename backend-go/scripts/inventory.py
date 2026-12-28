"""Check or rebuild the migration inventory from the Laravel router and test manifest."""
import argparse
import json
from pathlib import Path
import re
import subprocess

HERE = Path(__file__).resolve().parents[1]
ROOT = HERE.parent
TARGET = HERE / 'api' / 'laravel-routes.md'
GROUPS = {
    'Auth': (3, 'identity'), 'Mandal': (3, 'mandals'), 'Member': (3, 'members'),
    'Festival': (3, 'festivals'), 'Area': (3, 'areas'), 'Payment': (4, 'registration'),
    'ApplePayment': (4, 'registration'), 'ReceiptBook': (5, 'books'),
    'Vargani': (5, 'collections'), 'PublicReceipt': (5, 'receipts'),
    'Expense': (6, 'expenses'), 'Fund': (6, 'funds'), 'Dashboard': (7, 'reports'),
    'Report': (7, 'reports'), 'Sync': (8, 'sync'), 'EventStream': (9, 'events'),
    'Device': (9, 'notifications'), 'Notification': (9, 'notifications'),
    'AppUpdate': (9, 'updates'), 'Config': (9, 'config'), 'Closure': (9, 'web'),
}
REPLACEMENTS = {
    'setPin': 'PUT auth/security-pin',
    'changePassword': 'PUT auth/password',
    'Member@index': 'GET mandals/{mandal}/members',
    'Member@store': 'POST mandals/{mandal}/members',
    'Member@show': 'GET mandals/{mandal}/members/{member}',
    'Member@update': 'PATCH mandals/{mandal}/members/{member}',
    'Member@deactivate': 'POST mandals/{mandal}/members/{member}/deactivate',
    'Member@reactivate': 'POST mandals/{mandal}/members/{member}/reactivate',
    'Member@resetLogin': 'POST mandals/{mandal}/members/{member}/reset-login',
    'Member@financialSummary': 'GET mandals/{mandal}/members/{member}/financial-summary',
    'ReceiptBook@index': 'GET festivals/{festival}/receipt-books',
    'ReceiptBook@show': 'GET festivals/{festival}/receipt-books/{id}',
    'Vargani@index': 'GET festivals/{festival}/donations',
    'Vargani@show': 'GET festivals/{festival}/donations/{id}',
    'Expense@index': 'GET festivals/{festival}/expenses',
    'Expense@show': 'GET festivals/{festival}/expenses/{id}',
    'ReceiptBook@store': 'POST festivals/{festival}/receipt-books',
    'ReceiptBook@assign': 'PATCH festivals/{festival}/receipt-books/{id}',
    'ReceiptBook@updateStatus': 'PATCH festivals/{festival}/receipt-books/{id}',
    'Report@overview': 'GET festivals/{festival}/reports/overview',
    'Report@finalHisab': 'GET festivals/{festival}/reports/final-hisab',
    'Report@signFinalHisab': 'POST festivals/{festival}/reports/final-hisab/sign',
    'Report@unlockFinalHisab': 'POST festivals/{festival}/reports/final-hisab/unlock',
    'Auth@register': 'POST auth/register',
    'forgotPassword': 'POST auth/forgot-password',
    'resetPassword': 'POST auth/reset-password',
    'Mandal@store': 'POST mandals',
    'createOrder': 'POST payments/create-order',
    'Payment@verify': 'POST payments/verify',
    'ApplePayment@verify': 'POST payments/apple/verify',
    'ApplePayment@webhook': 'POST payments/apple/webhook',
    'appConfig': 'GET config/app',
    'login': 'POST auth/login', 'logout': 'POST auth/logout',
    'me': 'GET auth/me', 'refresh': 'POST auth/token/refresh',
    'Mandal@index': 'GET mandals', 'selectMandal': 'POST mandals/{mandal}/select',
    'Festival@index': 'GET mandals/{mandal}/festivals',
    'Festival@store': 'POST mandals/{mandal}/festivals',
    'Vargani@store': 'POST festivals/{festival}/donations',
    'Vargani@cancel': 'POST festivals/{festival}/donations/{id}/cancel',
    'Expense@store': 'POST festivals/{festival}/expenses',
    'markPaid': 'POST festivals/{festival}/expenses/{id}/pay',
    'moneyTrail': 'GET festivals/{festival}/ledger',
    'indexHandovers': 'GET festivals/{festival}/handovers',
    'storeHandover': 'POST festivals/{festival}/handovers',
    'verifyHandover': 'POST festivals/{festival}/handovers/{id}/decision',
    'Dashboard@summary': 'GET festivals/{festival}/dashboard',
    'Fund@summary': 'GET festivals/{festival}/funds',
    'publicReceipt': 'GET public/receipts/{id}',
}

REPLACEMENTS |= {
    'Mandal@show': 'GET mandals/{mandal}', 'Mandal@update': 'PATCH mandals/{mandal}',
    'Mandal@destroy': 'POST mandals/{mandal}/archive',
    'Area@index': 'GET mandals/{mandal}/areas', 'Area@store': 'POST mandals/{mandal}/areas',
    'Area@update': 'PATCH mandals/{mandal}/areas/{area}', 'Area@destroy': 'DELETE mandals/{mandal}/areas/{area}',
    'Festival@show': 'GET festivals/{festival}', 'Festival@update': 'PATCH festivals/{festival}',
    'updateMe': 'PATCH auth/me', 'deleteMe': 'DELETE auth/me', 'cancelDeletion': 'POST auth/me/cancel-deletion',
    'publicAccountDeletionRequest': 'POST public/account-deletion-request',
    'Vargani@export': 'GET festivals/{festival}/donations/export',
    'uploadSignature': 'PUT festivals/{festival}/donations/{id}/signature',
    'Expense@export': 'GET festivals/{festival}/expenses/export',
    'Expense@update': 'PATCH festivals/{festival}/expenses/{id}',
    'uploadBill': 'PUT festivals/{festival}/expenses/{id}/bill',
    'indexBankAccounts': 'GET festivals/{festival}/bank-accounts',
    'storeBankAccount': 'POST festivals/{festival}/bank-accounts',
    'updateBankAccount': 'PATCH festivals/{festival}/bank-accounts/{id}',
    'Fund@transfer': 'POST festivals/{festival}/transfers',
    'indexOtherIncome': 'GET festivals/{festival}/other-income',
    'storeOtherIncome': 'POST festivals/{festival}/other-income',
    'showHandover': 'GET festivals/{festival}/handovers/{id}',
    'typedReport': 'GET festivals/{festival}/reports/{type}',
    'Device@register': 'PUT devices/token',
    'Notification@index': 'GET notifications', 'markAllRead': 'POST notifications/read-all',
    'markRead': 'PATCH notifications/{id}/read', 'checkVersion': 'GET app/version',
}
# Reviewed: these have no Go route on purpose.
RETIRED = {
    'Vargani@pdf': 'The app builds this PDF on the phone. Donors print `/receipt/{id}`, which shows Marathi correctly',
    'finalHisabPdf': 'The app builds this PDF on the phone from `reports/final-hisab`',
    'batchPush': 'No client calls it. Offline entries are replayed one by one with their clientId, through the same checks',
    'pullDelta': 'No client calls it. Screens reload the festival lists',
    'stream': 'It only ever sent heartbeats. The app uses push messages and polling',
    'broadcastUpdatePush': 'Any mandal owner could message every device. Now the operator command `cmd/broadcast`',
    '/openapi.json': 'Published as `/openapi.yaml` only',
}

def render():
    out = subprocess.check_output(['php','-d','display_errors=stderr','artisan','route:list',
                                   '--json','--except-vendor'], cwd=ROOT, text=True)
    routes = json.loads(out)
    manifest = (ROOT / 'tests/Feature/ApiCoverage/RouteCoverageTest.php').read_text()
    owners = dict(re.findall(r"'([A-Z]+ api/v1/[^']+)' => '([^']+)'",manifest))
    rows = []
    seen = set()
    for r in routes:
        uri = r['uri']
        method = r['method'].split('|')[0]
        key = method + ' ' + uri
        name = r['action'].split('\\')[-1].replace('Controller','')
        cls, _, action = name.partition('@')
        milestone, module = GROUPS[cls]
        owner = owners.get(key,'').split('\\')[-1]
        if uri.startswith('api/v1/'):
            if not owner:
                raise ValueError('missing test mapping for '+key)
            seen.add(key)
        target = REPLACEMENTS.get(name,REPLACEMENTS.get(action,''))
        if cls == 'PublicReceipt':
            target = 'GET /'+uri
        if cls == 'Closure':
            target = 'GET /'+uri.lstrip('/')
            if uri == '/':
                target = 'GET /{$}'
        reason = RETIRED.get(name, RETIRED.get(action, RETIRED.get('/'+uri.lstrip('/'), '')))
        flags = ', '.join(m for m in r['middleware'] if m not in ('api','web')).replace(r'Tymon\JWTAuth\Http\Middleware\Authenticate','jwt.auth')
        methods = r['method'].replace('|',' / ')
        rows.append(f"| {methods} | `/{uri.lstrip('/')}` | {milestone} · {module} | {flags or 'public'} | {owner or 'web'} | {('Retired. '+reason) if reason else ('`'+target+'`') if target else 'pending'} |")
    if set(owners) != seen:
        raise ValueError('stale coverage entries '+repr(set(owners)-seen))
    return f"""# Laravel route inventory

The router lists {len(seen)} API and {len(routes)-len(seen)} web entries. Methods on the same line share a handler. The middleware column shows route guards only. Controller checks still apply. The last column identifies the first Go operation under `/api/v2` or an absolute web path. A match can cover only part of a legacy operation. Check the OpenAPI contract for fields and limitations. Retired routes state why they were not carried over.

| Methods | Laravel URI | Milestone and module | Middleware | Laravel test | Go operation |
|---|---|---|---|---|---|
""" + '\n'.join(rows) + '\n'

if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    data = render()
    if args.check:
        if TARGET.read_text() != data:
            raise SystemExit('Laravel routes changed. Review the differences before regenerating.')
    else:
        TARGET.write_text(data)
