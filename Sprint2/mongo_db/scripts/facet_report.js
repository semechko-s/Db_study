// Read-only analytics; optional isolated self-test: FACET_DEMO=1.
const demo = process.env.FACET_DEMO === '1';
const database = db.getSiblingDB(demo ? 'service_center_facet_' + new ObjectId().toHexString() : 'service_center');
function report(collection) {
    return collection.aggregate([
        { $facet: {
            summary: [{ $count: 'total_events' }],
            by_type: [{ $group: { _id: '$type', count: { $sum: 1 } } }, { $sort: { count: -1, _id: 1 } }],
            top_employees: [{ $group: { _id: '$author.pg_employee_id', count: { $sum: 1 } } }, { $sort: { count: -1, _id: 1 } }, { $limit: 10 }],
            by_day: [{ $group: { _id: { $dateToString: { format: '%Y-%m-%d', date: '$created_at', timezone: 'UTC' } }, count: { $sum: 1 } } }, { $sort: { _id: 1 } }]
        } },
        { $set: { summary: { $ifNull: [{ $arrayElemAt: ['$summary', 0] }, { total_events: 0 }] } } }
    ]).toArray()[0];
}
try {
    const events = database.request_events;
    if (demo) {
        const event = (request, type, employee, date) => ({ pg_request_id: NumberLong(String(request)), type, author: { pg_employee_id: NumberLong(String(employee)) }, created_at: new Date(date), payload: {} });
        events.insertMany([
            event(1, 'created', 10, '2026-11-28T10:00:00Z'),
            event(1, 'diagnostic_added', 10, '2026-11-28T12:00:00Z'),
            event(2, 'created', 20, '2026-11-29T10:00:00Z')
        ]);
    }
    const result = report(events);
    if (demo) {
        assert.deepEqual(3, result.summary.total_events);
        assert.deepEqual(2, result.by_type[0].count);
        assert.deepEqual('created', result.by_type[0]._id);
        assert.deepEqual(2, result.top_employees[0].count);
        assert.deepEqual(2, result.by_day[0].count);
        assert.deepEqual(1, result.by_day[1].count);
        assert.deepEqual(0, report(database.empty_events).summary.total_events);
    }
    printjson(result);
    if (demo) print('FACET DEMO OK');
} finally {
    if (demo) database.dropDatabase();
}
