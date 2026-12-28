<?php

namespace Tests\Feature;

use App\Enums\MemberRole;
use App\Models\Mandal;
use App\Models\MandalMember;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;
use Illuminate\Testing\TestResponse;
use Tests\Support\JwtAuth;
use Tests\TestCase;

/**
 * Customers buy in Apple's real store; TestFlight and Apple's own reviewers
 * buy in its test store. One server has to recognise both.
 */
class AppleBothStoresTest extends TestCase
{
    use JwtAuth, RefreshDatabase;

    private const REAL = 'https://api.storekit.itunes.apple.com/*';

    private const TEST = 'https://api.storekit-sandbox.itunes.apple.com/*';

    private User $user;

    private Mandal $mandal;

    private string $keyFile;

    protected function setUp(): void
    {
        parent::setUp();
        openssl_pkey_export(openssl_pkey_new(['private_key_type' => OPENSSL_KEYTYPE_EC, 'curve_name' => 'prime256v1']), $pem);
        file_put_contents($this->keyFile = tempnam(sys_get_temp_dir(), 'apple'), $pem);
        config([
            'services.apple_iap.enabled' => true,
            'services.apple_iap.bundle_id' => 'in.mandalhisab.app',
            'services.apple_iap.product_id' => 'mandal.registration.yearly',
            'services.apple_iap.issuer_id' => 'issuer',
            'services.apple_iap.key_id' => 'key',
            'services.apple_iap.private_key_path' => $this->keyFile,
        ]);
        Http::preventStrayRequests();

        $this->user = User::factory()->create();
        $this->mandal = Mandal::create([
            'name' => 'iOS Mandal', 'address' => '1 Test Lane', 'city' => 'Pune', 'pincode' => '411001',
            'contact_number' => '9876500002', 'created_by_user_id' => $this->user->id,
        ]);
        MandalMember::create([
            'mandal_id' => $this->mandal->id, 'user_id' => $this->user->id, 'role' => MemberRole::ADMIN,
            'is_default' => true, 'is_active' => true, 'joined_at' => now(),
        ]);
    }

    protected function tearDown(): void
    {
        unlink($this->keyFile);
        parent::tearDown();
    }

    public function test_a_real_purchase_is_accepted_without_asking_the_test_store(): void
    {
        Http::fake([self::REAL => $this->purchase('Production'), self::TEST => $this->unknown()]);

        $this->verify()->assertOk()->assertJsonPath('data.paid', true);

        $this->assertSame(now()->addYear()->toDateString(), $this->mandal->fresh()->registration_paid_through->toDateString());
        Http::assertSentCount(1);
        Http::assertSent(fn (Request $r) => $r->hasHeader('Authorization') && str_ends_with($r->url(), '/inApps/v1/transactions/t1'));
    }

    public function test_a_test_purchase_is_accepted_when_the_real_store_does_not_know_it(): void
    {
        Http::fake([self::REAL => $this->unknown(), self::TEST => $this->purchase('Sandbox')]);

        $this->verify()->assertOk()->assertJsonPath('data.paid', true);
        Http::assertSentCount(2);
    }

    public function test_a_purchase_neither_store_knows_is_refused(): void
    {
        Http::fake([self::REAL => $this->unknown(), self::TEST => $this->unknown()]);

        $this->verify()->assertStatus(500)->assertJsonPath('error.code', 'PAYMENT_GATEWAY_ERROR');
        $this->assertNull($this->mandal->fresh()->registration_paid_through);
    }

    /** @dataProvider realStoreTrouble */
    public function test_trouble_at_the_real_store_never_falls_back_to_the_test_store(int $status): void
    {
        Http::fake([self::REAL => Http::response([], $status), self::TEST => $this->purchase('Sandbox')]);

        $this->verify()->assertStatus(500)->assertJsonPath('error.code', 'PAYMENT_GATEWAY_ERROR');
        Http::assertSentCount(1);
        $this->assertDatabaseCount('registration_payments', 0);
    }

    public static function realStoreTrouble(): array
    {
        return ['our key refused' => [401], 'too many requests' => [429], 'Apple down' => [500]];
    }

    public function test_the_test_store_cannot_pass_off_a_purchase_as_real(): void
    {
        Http::fake([self::REAL => $this->unknown(), self::TEST => $this->purchase('Production')]);

        $this->verify()->assertStatus(500);
        $this->assertDatabaseCount('registration_payments', 0);
    }

    public function test_a_renewal_notice_from_the_real_store_extends_the_year(): void
    {
        Http::fake([self::REAL => Http::sequence()
            ->pushResponse($this->purchase('Production'))
            ->pushResponse($this->purchase('Production', 't2', now()->addYears(2)))]);
        $this->verify()->assertOk();

        $this->postJson('/api/v1/payments/apple/webhook', ['signedPayload' => $this->jws([
            'notificationType' => 'DID_RENEW',
            'data' => ['signedTransactionInfo' => $this->jws(['transactionId' => 't2'])],
        ])])->assertOk();

        $this->assertSame(now()->addYears(2)->toDateString(), $this->mandal->fresh()->registration_paid_through->toDateString());
    }

    private function verify(): TestResponse
    {
        return $this->withHeaders($this->authHeaders($this->user))
            ->postJson('/api/v1/payments/apple/verify', ['transactionId' => 't1', 'mandalId' => $this->mandal->id]);
    }

    private function unknown()
    {
        return Http::response(['errorCode' => 4040010, 'errorMessage' => 'Transaction id not found.'], 404);
    }

    private function purchase(string $environment, string $id = 't1', $expires = null)
    {
        return Http::response(['signedTransactionInfo' => $this->jws([
            'transactionId' => $id, 'originalTransactionId' => 't1', 'productId' => 'mandal.registration.yearly',
            'bundleId' => 'in.mandalhisab.app', 'environment' => $environment, 'price' => 149000, 'currency' => 'INR',
            'purchaseDate' => now()->getTimestampMs(), 'expiresDate' => ($expires ?? now()->addYear())->getTimestampMs(),
        ])]);
    }

    private function jws(array $payload): string
    {
        $part = fn (string $s) => rtrim(strtr(base64_encode($s), '+/', '-_'), '=');

        return $part('{"alg":"ES256"}').'.'.$part(json_encode($payload)).'.sig';
    }
}
