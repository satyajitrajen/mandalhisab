<?php

namespace Tests\Feature;

use App\Enums\MemberRole;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Tests\Support\JwtAuth;
use Tests\TestCase;

class MandalUpdateTest extends TestCase
{
    use JwtAuth, RefreshDatabase;

    public function test_details_are_checked_and_optional_ones_can_be_cleared(): void
    {
        $ctx = $this->makeFestivalContext(MemberRole::ADMIN->value);
        $mandal = $ctx['mandal'];
        $url = '/api/v1/mandals/'.$mandal->id;
        $this->withHeaders($this->authHeaders($ctx['user']));

        $this->putJson($url, ['city' => 'Pune', 'wardNumber' => '4', 'registrationNumber' => 'MH/12', 'upiId' => 'club@okaxis'])->assertStatus(200);
        $this->assertSame(['Pune', '4', 'MH/12', 'club@okaxis'], array_values($mandal->fresh()->only(['city', 'ward_number', 'registration_number', 'upi_id'])));

        foreach (['name' => 'x', 'city' => 'x', 'pincode' => '012345', 'contactNumber' => '1234567890'] as $field => $bad) {
            $this->putJson($url, [$field => $bad])->assertStatus(422);
        }

        // Sent empty clears it; left out keeps it. Required details never clear.
        $this->putJson($url, ['wardNumber' => '', 'upiId' => null, 'city' => ''])->assertStatus(200);
        $this->assertSame(['Pune', null, 'MH/12', null], array_values($mandal->fresh()->only(['city', 'ward_number', 'registration_number', 'upi_id'])));
    }
}
