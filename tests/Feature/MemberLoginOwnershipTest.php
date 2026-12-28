<?php

namespace Tests\Feature;

use App\Enums\MemberRole;
use App\Models\IdempotencyRecord;
use App\Models\MandalMember;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Hash;
use Illuminate\Testing\TestResponse;
use Tests\Support\JwtAuth;
use Tests\TestCase;

/**
 * An admin may look after a login only if their own mandal created it.
 * Knowing someone's phone number must never be a way into their account.
 */
class MemberLoginOwnershipTest extends TestCase
{
    use JwtAuth, RefreshDatabase;

    private const PHONE = '9811111111';

    private array $ctx;

    protected function setUp(): void
    {
        parent::setUp();
        $this->ctx = $this->makeFestivalContext(MemberRole::ADMIN->value);
    }

    private function as(User $user): static
    {
        return $this->flushHeaders()->withHeaders($this->authHeaders($user));
    }

    private function add(array $ctx, string $phone = self::PHONE, string $role = 'COLLECTOR'): TestResponse
    {
        return $this->as($ctx['user'])->postJson("/api/v1/mandals/{$ctx['mandal']->id}/members", [
            'fullName' => 'New Person', 'phone' => $phone, 'role' => $role,
        ])->assertStatus(201);
    }

    private function resetLogin(array $ctx, string $member): TestResponse
    {
        return $this->as($ctx['user'])->postJson("/api/v1/mandals/{$ctx['mandal']->id}/members/$member/reset-login");
    }

    private function edit(array $ctx, string $member, array $body): TestResponse
    {
        return $this->as($ctx['user'])->patchJson("/api/v1/mandals/{$ctx['mandal']->id}/members/$member", $body);
    }

    private function login(string $password, string $phone = self::PHONE): TestResponse
    {
        return $this->flushHeaders()->postJson('/api/v1/auth/login', ['usernameOrPhone' => $phone, 'password' => $password]);
    }

    /** Someone who signed up on their own. */
    private function independentPerson(): User
    {
        return User::factory()->create([
            'full_name' => 'Real Owner', 'phone' => self::PHONE, 'username' => self::PHONE, 'password' => 'their-own-pass1',
        ]);
    }

    public function test_adding_someone_by_phone_gives_no_control_over_their_account(): void
    {
        $owner = $this->independentPerson();
        $added = $this->add($this->ctx);
        $this->assertNull($added->json('data.temporaryPassword'));
        $member = $added->json('data.id');

        $refused = $this->resetLogin($this->ctx, $member)->assertStatus(403);
        $this->assertStringNotContainsString('temporaryPassword', $refused->getContent());
        $this->edit($this->ctx, $member, ['phone' => '9822222222'])->assertStatus(403);
        $this->edit($this->ctx, $member, ['fullName' => 'Someone Else'])->assertStatus(403);
        // The older address of the same edit.
        $this->as($this->ctx['user'])->patchJson("/api/v1/members/$member", ['phone' => '9822222222'])->assertStatus(403);

        $owner->refresh();
        $this->assertSame([self::PHONE, 'Real Owner'], [$owner->phone, $owner->full_name]);
        $this->login('their-own-pass1')->assertStatus(200);
    }

    public function test_a_refused_edit_changes_nothing_but_role_and_area_still_can(): void
    {
        $this->independentPerson();
        $member = $this->add($this->ctx)->json('data.id');

        $this->edit($this->ctx, $member, ['phone' => '9822222222', 'role' => 'TREASURER', 'area' => 'East'])->assertStatus(403);
        $this->assertDatabaseHas('mandal_members', ['id' => $member, 'role' => 'COLLECTOR', 'area' => null]);

        // Unchanged details may be sent along.
        $this->edit($this->ctx, $member, [
            'fullName' => 'Real Owner', 'phone' => '+91 98111 11111', 'role' => 'TREASURER', 'area' => 'East',
        ])->assertStatus(200)->assertJsonPath('data.role', 'TREASURER')->assertJsonPath('data.area', 'East');
    }

    public function test_someone_who_runs_another_mandal_is_safe(): void
    {
        $this->makeFestivalContext(MemberRole::ADMIN->value, $this->independentPerson());
        $member = $this->add($this->ctx)->json('data.id');

        $this->resetLogin($this->ctx, $member)->assertStatus(403);
        $this->login('their-own-pass1')->assertStatus(200);
    }

    public function test_the_mandal_that_created_a_login_can_reset_it_and_old_sessions_end(): void
    {
        $added = $this->add($this->ctx);
        $member = $added->json('data.id');
        $session = $this->login($added->json('data.temporaryPassword'))->assertStatus(200)->json('data.refreshToken');

        $password = $this->resetLogin($this->ctx, $member)->assertStatus(200)->json('data.temporaryPassword');

        $this->login($added->json('data.temporaryPassword'))->assertStatus(401);
        $this->flushHeaders()->postJson('/api/v1/auth/token/refresh', ['refreshToken' => $session])->assertStatus(401);
        $this->login($password)->assertStatus(200);
        $this->edit($this->ctx, $member, ['phone' => '9822222222', 'fullName' => 'Corrected'])->assertStatus(200);
        $this->login($password, '9822222222')->assertStatus(200);
    }

    public function test_the_new_password_is_never_kept_readable(): void
    {
        $member = $this->add($this->ctx)->json('data.id');
        $this->withHeader('Idempotency-Key', 'reset-1');
        $url = "/api/v1/mandals/{$this->ctx['mandal']->id}/members/$member/reset-login";
        $password = $this->withHeaders($this->authHeaders($this->ctx['user']))
            ->postJson($url)->assertStatus(200)->json('data.temporaryPassword');

        $this->assertDatabaseMissing('idempotency_records', ['route' => ltrim($url, '/')]);
        $this->login($password)->assertStatus(200);
    }

    public function test_joining_a_second_mandal_ends_the_first_ones_control(): void
    {
        $first = $this->add($this->ctx)->json('data.id');
        $other = $this->makeFestivalContext(MemberRole::ADMIN->value);
        $second = $this->add($other)->json('data.id');

        $this->resetLogin($this->ctx, $first)->assertStatus(403);
        $this->resetLogin($other, $second)->assertStatus(403);

        // Leaving one of them does not hand the login back.
        MandalMember::whereKey($second)->update(['is_active' => false]);
        $this->resetLogin($this->ctx, $first)->assertStatus(403);
    }

    public function test_an_admin_login_belongs_to_that_admin_for_good(): void
    {
        $member = $this->add($this->ctx)->json('data.id');
        $this->edit($this->ctx, $member, ['role' => 'ADMIN'])->assertStatus(200);
        $this->resetLogin($this->ctx, $member)->assertStatus(403);
        $this->edit($this->ctx, $member, ['phone' => '9822222222'])->assertStatus(403);

        // Demoting them first is not a way round it.
        $this->edit($this->ctx, $member, ['role' => 'COLLECTOR'])->assertStatus(200);
        $this->resetLogin($this->ctx, $member)->assertStatus(403);
    }

    public function test_an_inactive_members_login_is_not_reset(): void
    {
        $member = $this->add($this->ctx)->json('data.id');
        MandalMember::whereKey($member)->update(['is_active' => false]);
        $this->resetLogin($this->ctx, $member)->assertStatus(403);
    }

    public function test_an_admin_can_still_correct_their_own_details(): void
    {
        $own = MandalMember::where('user_id', $this->ctx['user']->id)->value('id');
        $this->edit($this->ctx, $own, ['fullName' => 'My New Name', 'phone' => '9822222222'])->assertStatus(200);
        $this->assertSame('My New Name', $this->ctx['user']->fresh()->full_name);
        // A borrowed phone must not be a way to skip the present password.
        $this->resetLogin($this->ctx, $own)->assertStatus(403);
    }

    public function test_a_number_someone_signs_in_with_cannot_be_given_to_another(): void
    {
        User::factory()->create(['phone' => '9833333333', 'username' => '9844444444']);
        $member = $this->add($this->ctx)->json('data.id');
        $this->edit($this->ctx, $member, ['phone' => '9844444444'])->assertStatus(422);
    }

    public function test_upgrade_marks_only_logins_a_mandal_created(): void
    {
        $made = $this->add($this->ctx)->json('data.id');
        $admin = $this->add($this->ctx, '9822222222', 'ADMIN')->json('data.id');
        $owner = User::factory()->create(['phone' => '9833333333']);
        $linked = $this->add($this->ctx, '9833333333')->json('data.id');
        $creator = MandalMember::where('user_id', $this->ctx['user']->id)->first();
        $creator->update(['role' => 'COLLECTOR']); // signed up with this mandal, later demoted
        $this->ctx['mandal']->update(['created_by_user_id' => $this->ctx['user']->id]);
        User::whereKey($owner->id)->update(['created_at' => now()->subDay()]);

        IdempotencyRecord::create([
            'idempotency_key' => 'old', 'user_id' => $owner->id, 'route' => "api/v1/mandals/m/members/$made/reset-login",
            'request_hash' => 'x', 'response_body' => '{}', 'expires_at' => now(),
        ]);

        $migration = require database_path('migrations/2026_12_28_000001_add_managed_login_to_mandal_members.php');
        $migration->down();
        $migration->up();

        $this->assertDatabaseCount('idempotency_records', 0);
        $marked = MandalMember::where('managed_login', true)->pluck('id')->all();
        $this->assertSame([$made], $marked, json_encode(compact('made', 'admin', 'linked')));
    }
}
