<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * True only when this mandal created the person's login. Without it an
     * admin could add anyone by phone number and reset their password.
     */
    public function up(): void
    {
        Schema::table('mandal_members', function (Blueprint $table) {
            $table->boolean('managed_login')->default(false)->after('is_active');
        });

        // A login made by a mandal is saved together with its membership;
        // someone who already had an account joined later. When unsure, false:
        // the person keeps sole control of their login.
        DB::table('mandal_members as m')
            ->join('users as u', 'u.id', '=', 'm.user_id')
            ->join('mandals as d', 'd.id', '=', 'm.mandal_id')
            ->whereNotIn('m.role', ['ADMIN', 'SUPER_ADMIN'])
            ->whereColumn('d.created_by_user_id', '!=', 'm.user_id')
            ->whereNotNull('m.created_at')
            ->whereNotNull('u.created_at')
            ->get(['m.id', 'm.created_at as joined', 'u.created_at as registered'])
            ->filter(fn ($row) => abs(strtotime($row->joined) - strtotime($row->registered)) <= 5)
            ->pluck('id')
            ->chunk(500)
            ->each(fn ($ids) => DB::table('mandal_members')->whereIn('id', $ids)->update(['managed_login' => true]));

        // Earlier resets left the new password readable here.
        DB::table('idempotency_records')->where('route', 'like', '%/reset-login')->delete();
    }

    public function down(): void
    {
        Schema::table('mandal_members', function (Blueprint $table) {
            $table->dropColumn('managed_login');
        });
    }
};
